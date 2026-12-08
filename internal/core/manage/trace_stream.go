package manage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
)

type traceStreamStatus struct {
	Seq     string                `json:"seq,omitempty"`
	Capture tracing.CaptureStatus `json:"capture"`
	Gap     *tracing.CaptureGap   `json:"gap,omitempty"`
	Reason  string                `json:"reason,omitempty"`
}

// selectLogStream 保留旧日志流，只在显式选择时读取追踪更新。
func (s *Service) selectLogStream(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("format") == "trace" {
		s.streamTrace(w, r)
		return
	}
	s.streamLogs(w, r)
}

// streamWatermark 解析实时游标，优先使用客户端最后确认的 SSE ID。
func streamWatermark(r *http.Request) (*tracing.Watermark, error) {
	query, err := traceParameters(r)
	if err != nil {
		return nil, err
	}
	if err := allowedTraceParameters(query, []string{"format", "cursor"}, nil); err != nil {
		return nil, err
	}
	raw := r.Header.Get("Last-Event-ID")
	if raw == "" {
		raw = query.Get("cursor")
	}
	if raw == "" {
		return nil, nil
	}
	cursor, err := decodeTraceCursor(raw)
	if err != nil || cursor.Anchor != nil || cursor.Scope != "" || cursor.Previous {
		return nil, errTraceCursor
	}
	return &cursor.Watermark, nil
}

// streamTrace 核对起始水位，逐批发送最新版本并在等候时释放连接。
func (s *Service) streamTrace(w http.ResponseWriter, r *http.Request) {
	// 1. 在发送头前确认当前库与起点，断线客户端才能识别 409。
	var capture tracing.CaptureStatus
	requested, err := streamWatermark(r)
	if err == nil {
		err = s.traceAvailable()
	}
	if err == nil && !s.opt.Trace.Writing() {
		err = errTraceStopped
	}
	if err != nil {
		traceFailure(w, r, err, capture)
		return
	}

	store := s.opt.Trace
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	controller := http.NewResponseController(w)
	finished := make(chan struct{})
	defer func() {
		cancel()
		<-finished
		_ = controller.SetWriteDeadline(time.Time{})
	}()
	go func() {
		defer close(finished)
		select {
		case <-s.opt.Stopping:
			cancel()
			_ = controller.SetWriteDeadline(time.Now())
		case <-ctx.Done():
		}
	}()

	var watermark tracing.Watermark
	err = store.Read(ctx, requested, func(snapshot *tracing.Snapshot) error {
		watermark = snapshot.Current
		if requested != nil {
			watermark = *requested
		}
		var err error
		capture, err = snapshot.Status(nil, nil)
		return err
	})
	if err != nil {
		traceFailure(w, r, err, capture)
		return
	}
	if capture.Write == "stopped" {
		traceFailure(w, r, errTraceStopped, capture)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	send := func(event string, seq *int64, payload any) error {
		id := ""
		if seq != nil {
			position := watermark
			position.Seq = *seq
			id = encodeTraceCursor(traceCursor{Watermark: position})
		}
		return writeTraceEvent(ctx, w, controller, s.opt.Tuning.RequestTimeout, event, id, payload)
	}
	if err := send("ready", &watermark.Seq, traceStreamStatus{Seq: strconv.FormatInt(watermark.Seq, 10), Capture: capture}); err != nil {
		return
	}

	// 2. 先取提交通知，再读短事务。读空时等待即可覆盖两者之间的提交。
	for ctx.Err() == nil {
		change := store.Changed()
		var updates []tracing.Update
		var next int64
		var status tracing.CaptureStatus
		err := store.Read(ctx, &watermark, func(snapshot *tracing.Snapshot) error {
			var err error
			status, err = snapshot.Status(nil, nil)
			if err != nil {
				return err
			}
			updates, next, err = snapshot.Updates(watermark.Seq)
			return err
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, tracing.ErrCursorExpired) {
				_ = send("reset", nil, struct {
					Reason string `json:"reason"`
				}{"cursor_expired"})
			} else {
				slog.Error("Failed to read trace stream updates.", "error", err)
				capture.Write, capture.HasGaps = "stopped", true
				_ = send("capture", nil, traceStreamStatus{Capture: capture, Reason: "trace_store_unavailable"})
			}
			return
		}

		advanced := next > watermark.Seq
		for _, update := range updates {
			event, payload := traceEvent(update, status)
			if err := send(event, &update.Seq, payload); err != nil {
				return
			}
			watermark.Seq = update.Seq
		}
		if next > watermark.Seq {
			if err := send("ready", &next, traceStreamStatus{Seq: strconv.FormatInt(next, 10), Capture: status}); err != nil {
				return
			}
			watermark.Seq = next
		}
		if status != capture {
			message := traceStreamStatus{Capture: status}
			if status.Write == "stopped" {
				message.Reason = "trace_store_unavailable"
			}
			if err := send("capture", nil, message); err != nil {
				return
			}
			capture = status
		}
		if advanced {
			continue
		}
		if status.Write == "stopped" {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-change:
		}
	}
}

// traceEvent 将只读变更映射为与管理查询一致的事件对象。
func traceEvent(update tracing.Update, status tracing.CaptureStatus) (string, any) {
	switch {
	case update.Log != nil:
		return "log", update.Log
	case update.Trace != nil:
		return "trace", update.Trace
	case update.Span != nil:
		return "span", update.Span
	default:
		return "capture", traceStreamStatus{Seq: strconv.FormatInt(update.Seq, 10), Capture: status, Gap: update.Gap}
	}
}

// writeTraceEvent 限制单次慢写占用，不为实时等待设置超时。
func writeTraceEvent(ctx context.Context, w http.ResponseWriter, controller *http.ResponseController, timeout time.Duration, event, id string, payload any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode trace event: %w", err)
	}
	if err := controller.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if id != "" {
		_, err = fmt.Fprintf(w, "event: %s\nid: %s\ndata: %s\n\n", event, id, data)
	} else {
		_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
	}
	if err != nil {
		return err
	}
	if err := controller.Flush(); err != nil {
		return err
	}
	return controller.SetWriteDeadline(time.Time{})
}
