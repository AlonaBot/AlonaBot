package logs

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	input "github.com/AlonaBot/AlonaBot/internal/api/internal/request"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/tracing"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

var (
	errTraceDisabled = errors.New("trace capture is disabled")
	errTraceCursor   = errors.New("cursor does not match the request")
	errTraceStopped  = errors.New("trace store is unavailable")
)

const traceContentDisabled = "disabled"

type traceSnapshotResponse struct {
	Seq     string                `json:"snapshot_seq"`
	Resume  string                `json:"resume_cursor"`
	Capture tracing.CaptureStatus `json:"capture"`
}

type tracePageResponse struct {
	traceSnapshotResponse
	Previous *string `json:"prev_cursor"`
	Next     *string `json:"next_cursor"`
}

type traceErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"safe_message"`
	Reason  string `json:"reason"`
}

// RegisterTrace 注册调用追踪的只读管理端点。
func (s *Handler) RegisterTrace(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/logs/query", s.queryTraceLogs)
	mux.HandleFunc("GET "+adminapi.Prefix+"/traces/{id}", s.traceDetail)
	mux.HandleFunc("GET "+adminapi.Prefix+"/traces/{id}/executions", s.traceExecutions)
	mux.HandleFunc("GET "+adminapi.Prefix+"/traces/{id}/spans", s.traceSpans)
	mux.HandleFunc("GET "+adminapi.Prefix+"/traces/{id}/logs", s.traceLogs)
}

// traceAvailable 区分本次启动关闭持久化与追踪库失败。
func (s *Handler) traceAvailable() error {
	if !s.TraceEnabled {
		return errTraceDisabled
	}
	if s.Trace == nil {
		return errTraceStopped
	}
	return nil
}

// traceFailure 将只读错误映射为独立的管理状态和安全消息。
func traceFailure(w http.ResponseWriter, r *http.Request, err error, capture tracing.CaptureStatus) {
	if r.Context().Err() != nil {
		return
	}

	// 1. 按失败原因选择管理状态。索引追赶期间，缺少记录可能只是尚未索引。
	status := http.StatusInternalServerError
	body := traceErrorBody{"INTERNAL", "failed to read retained log data", "trace_read_failed"}
	var argument *validate.Error
	switch {
	case errors.As(err, &argument):
		status, body = http.StatusBadRequest, traceErrorBody{"INVALID_ARGUMENT", argument.Message, "invalid_parameter"}
	case errors.Is(err, errTraceCursor):
		status, body = http.StatusBadRequest, traceErrorBody{"INVALID_ARGUMENT", errTraceCursor.Error(), "invalid_cursor"}
	case errors.Is(err, tracing.ErrCursorAhead):
		status, body = http.StatusBadRequest, traceErrorBody{"INVALID_ARGUMENT", "cursor is ahead of committed data", "invalid_cursor"}
	case errors.Is(err, tracing.ErrCursorExpired):
		status, body = http.StatusConflict, traceErrorBody{"FAILED_PRECONDITION", "cursor expired; reload the snapshot", "cursor_expired"}
	case errors.Is(err, errTraceDisabled):
		status, body = http.StatusPreconditionFailed, traceErrorBody{"FAILED_PRECONDITION", errTraceDisabled.Error(), "trace_disabled"}
	case errors.Is(err, tracing.ErrReadUnavailable), errors.Is(err, errTraceStopped):
		status, body = http.StatusServiceUnavailable, traceErrorBody{"UNAVAILABLE", errTraceStopped.Error(), "trace_store_unavailable"}
	case errors.Is(err, tracing.ErrTraceNotFound), errors.Is(err, tracing.ErrSpanNotFound):
		switch capture.Index {
		case "catching_up":
			status, body = http.StatusServiceUnavailable, traceErrorBody{"UNAVAILABLE", "log index is catching up", "index_catching_up"}
		default:
			status = http.StatusNotFound
			body = traceErrorBody{"NOT_FOUND", "trace not found", "trace_not_found"}
			if errors.Is(err, tracing.ErrSpanNotFound) {
				body = traceErrorBody{"NOT_FOUND", "span not found in trace", "span_not_found"}
			}
		}
	}

	// 2. 在本地保留读取故障，给客户端写入对应的安全错误。
	if status == http.StatusInternalServerError || errors.Is(err, tracing.ErrReadUnavailable) {
		slog.Error("Failed to query retained trace records.", "error", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Error("Failed to write the trace query error.", "error", err)
	}
}

// traceParameters 保留无效 URL 参数的解析错误。
func traceParameters(r *http.Request) (url.Values, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, problem.Invalid("invalid trace query parameters: " + err.Error())
	}
	return query, nil
}

// traceSnapshotFor 构造可从本次查询水位接续的实时游标。
func traceSnapshotFor(snapshot *tracing.Snapshot, watermark *tracing.Watermark, capture tracing.CaptureStatus) traceSnapshotResponse {
	current := snapshot.Current
	if watermark != nil {
		current = *watermark
	}
	return traceSnapshotResponse{Seq: strconv.FormatInt(current.Seq, 10), Resume: encodeTraceCursor(traceCursor{Watermark: current}), Capture: capture}
}

// tracePageFor 返回绑定同一水位和作用域的前后游标。
func tracePageFor[T any](base traceSnapshotResponse, page tracing.Page[T], scope string, current tracing.Watermark, existing *tracing.Watermark) tracePageResponse {
	if existing != nil {
		current = *existing
	}
	response := tracePageResponse{traceSnapshotResponse: base}
	if page.Previous != nil {
		prev := encodeTraceCursor(traceCursor{Watermark: current, Scope: scope, Anchor: page.Previous, Previous: true})
		response.Previous = &prev
	}
	if page.Next != nil {
		next := encodeTraceCursor(traceCursor{Watermark: current, Scope: scope, Anchor: page.Next})
		response.Next = &next
	}
	return response
}

// readTrace 在快照关闭后才发送响应，将取消传递到文件和 SQL。
func (s *Handler) readTrace(w http.ResponseWriter, r *http.Request, watermark *tracing.Watermark, from, to *int64, trace string, query func(*tracing.Snapshot, traceSnapshotResponse) (any, error)) {
	var capture tracing.CaptureStatus
	if err := s.traceAvailable(); err != nil {
		traceFailure(w, r, err, capture)
		return
	}

	var result any
	err := s.Trace.Read(r.Context(), watermark, func(snapshot *tracing.Snapshot) error {
		var err error
		if trace != "" {
			capture, err = snapshot.TraceStatus(trace)
		} else {
			capture, err = snapshot.Status(from, to)
		}
		if err != nil {
			return err
		}
		result, err = query(snapshot, traceSnapshotFor(snapshot, watermark, capture))
		return err
	})
	if err != nil {
		traceFailure(w, r, err, capture)
		return
	}
	response.Respond(w, result, nil)
}

// queryTraceLogs 读取双视图列表和新快照的精确计数。
func (s *Handler) queryTraceLogs(w http.ResponseWriter, r *http.Request) {
	query, err := traceParameters(r)
	if err != nil {
		traceFailure(w, r, err, tracing.CaptureStatus{})
		return
	}
	filter, err := s.parseTraceLogQuery(query)
	if err != nil {
		traceFailure(w, r, err, tracing.CaptureStatus{})
		return
	}

	scope := pageScope("logs", filter)
	view, order := "raw", "file"
	if filter.TraceView {
		view, order = "trace", "display"
	}
	watermark, err := pageCursor(query.Get("cursor"), scope, order, &filter.Page)
	if err != nil {
		traceFailure(w, r, err, tracing.CaptureStatus{})
		return
	}

	s.readTrace(w, r, watermark, filter.From, filter.To, "", func(snapshot *tracing.Snapshot, base traceSnapshotResponse) (any, error) {
		page, counts, err := snapshot.LogPage(filter)
		return struct {
			tracePageResponse
			View   string             `json:"view"`
			Rows   []tracing.LogRow   `json:"rows"`
			Counts *tracing.LogCounts `json:"counts,omitempty"`
		}{tracePageFor(base, page, scope, snapshot.Current, watermark), view, page.Rows, counts}, err
	})
}

// detailTraceID 校验管理路径中的 Trace 标识和允许的查询字段。
func detailTraceID(r *http.Request, allowed ...string) (string, url.Values, error) {
	id, err := input.TraceID(r.PathValue("id"))
	if err != nil {
		return "", nil, err
	}
	query, err := traceParameters(r)
	if err != nil {
		return "", nil, err
	}
	return id, query, allowedTraceParameters(query, allowed, nil)
}

// traceDetail 返回保留摘要、根节点及采集缺口。
func (s *Handler) traceDetail(w http.ResponseWriter, r *http.Request) {
	id, _, err := detailTraceID(r)
	if err != nil {
		traceFailure(w, r, err, tracing.CaptureStatus{})
		return
	}
	s.readTrace(w, r, nil, nil, nil, id, func(snapshot *tracing.Snapshot, base traceSnapshotResponse) (any, error) {
		detail, err := snapshot.Detail(id)
		return struct {
			traceSnapshotResponse
			tracing.TraceDetail
			ContentState string `json:"content_state"`
		}{base, detail, traceContentDisabled}, err
	})
}

type traceDetailPage struct {
	Trace, Span, Parent, Scope string
	Limit                      int
}

// traceSpans 读取树的一层，或按步骤身份直接返回保留路径。
func (s *Handler) traceSpans(w http.ResponseWriter, r *http.Request) {
	id, query, err := detailTraceID(r, "parent_span_id", "span_id", "limit", "cursor")
	if err != nil {
		traceFailure(w, r, err, tracing.CaptureStatus{})
		return
	}

	if query.Has("span_id") {
		span, err := input.TraceID(query.Get("span_id"))
		if err == nil && len(query) != 1 {
			err = problem.Invalid("span_id is incompatible with parent_span_id, limit, and cursor")
		}
		if err != nil {
			traceFailure(w, r, err, tracing.CaptureStatus{})
			return
		}
		s.readTrace(w, r, nil, nil, nil, id, func(snapshot *tracing.Snapshot, base traceSnapshotResponse) (any, error) {
			path, err := snapshot.LocateSpan(id, span)
			return struct {
				traceSnapshotResponse
				tracing.SpanPath
				ContentState string `json:"content_state"`
			}{base, path, traceContentDisabled}, err
		})
		return
	}

	parent := ""
	if query.Has("parent_span_id") {
		parent, err = input.TraceID(query.Get("parent_span_id"))
		if err != nil {
			traceFailure(w, r, err, tracing.CaptureStatus{})
			return
		}
	}
	limit, err := s.pageLimit(query)
	if err != nil {
		traceFailure(w, r, err, tracing.CaptureStatus{})
		return
	}
	pageRequest := tracing.PageRequest{Limit: limit}
	scope := pageScope("spans", traceDetailPage{Trace: id, Parent: parent, Limit: limit})
	watermark, err := pageCursor(query.Get("cursor"), scope, "span", &pageRequest)
	if err != nil {
		traceFailure(w, r, err, tracing.CaptureStatus{})
		return
	}
	s.readTrace(w, r, watermark, nil, nil, id, func(snapshot *tracing.Snapshot, base traceSnapshotResponse) (any, error) {
		page, err := snapshot.Children(id, parent, pageRequest)
		return struct {
			tracePageResponse
			Spans        []tracing.SpanSummary `json:"spans"`
			ContentState string                `json:"content_state"`
		}{tracePageFor(base, page, scope, snapshot.Current, watermark), page.Rows, traceContentDisabled}, err
	})
}

// traceLogs 返回整条 Trace 或步骤作用域内的原始日志。
func (s *Handler) traceLogs(w http.ResponseWriter, r *http.Request) {
	id, query, err := detailTraceID(r, "span_id", "scope", "limit", "cursor")
	if err != nil {
		traceFailure(w, r, err, tracing.CaptureStatus{})
		return
	}

	span, scopeName := "", query.Get("scope")
	if query.Has("span_id") {
		span, err = input.TraceID(query.Get("span_id"))
		if err != nil {
			traceFailure(w, r, err, tracing.CaptureStatus{})
			return
		}
		if scopeName == "" {
			scopeName = "direct"
		}
	}
	if scopeName != "" && (span == "" || scopeName != "direct" && scopeName != "subtree") {
		traceFailure(w, r, problem.Invalid("scope requires span_id and must be direct or subtree"), tracing.CaptureStatus{})
		return
	}
	limit, err := s.pageLimit(query)
	if err != nil {
		traceFailure(w, r, err, tracing.CaptureStatus{})
		return
	}
	pageRequest := tracing.PageRequest{Limit: limit}
	scope := pageScope("trace_logs", traceDetailPage{Trace: id, Span: span, Scope: scopeName, Limit: limit})
	watermark, err := pageCursor(query.Get("cursor"), scope, "file", &pageRequest)
	if err != nil {
		traceFailure(w, r, err, tracing.CaptureStatus{})
		return
	}

	s.readTrace(w, r, watermark, nil, nil, id, func(snapshot *tracing.Snapshot, base traceSnapshotResponse) (any, error) {
		page, err := snapshot.TraceLogs(id, span, scopeName == "subtree", pageRequest)
		return struct {
			tracePageResponse
			Logs []*tracing.LogRecord `json:"logs"`
		}{tracePageFor(base, page, scope, snapshot.Current, watermark), page.Rows}, err
	})
}

// traceExecutions 返回同一追踪下按时间排列的 Agent 事件。
func (s *Handler) traceExecutions(w http.ResponseWriter, r *http.Request) {
	id, _, err := detailTraceID(r)
	if err == nil {
		err = s.traceAvailable()
	}
	if err != nil {
		traceFailure(w, r, err, tracing.CaptureStatus{})
		return
	}
	events, err := s.Trace.Executions(r.Context(), id)
	response.Respond(w, events, err)
}
