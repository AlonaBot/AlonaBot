// Package logs 提供日志与追踪查询的管理入口。
package logs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	logadmin "github.com/AlonaBot/AlonaBot/internal/core/logging/admin"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

const logDateLayout = "2006-01-02"

type logFilter struct {
	source string
	level  slog.Level
	trace  string
}

// logQuery 解析日志来源、级别和 Trace 筛选条件。
func logQuery(r *http.Request) (logFilter, error) {
	query := r.URL.Query()
	level := query.Get("level")
	if level == "" {
		level = "debug"
	}
	parsed, err := logadmin.ParseLevel(level, false)
	return logFilter{source: query.Get("source"), level: parsed, trace: query.Get("trace")}, err
}

// match 检查记录是否满足来源、最低日志级别和 Trace 条件。
func (f logFilter) match(record logging.Record) bool {
	return (f.source == "" || f.source == record.Source) && record.Level >= f.level && (f.trace == "" || f.trace == record.TraceID)
}

// Register 注册近期、历史与实时日志，以及日志级别、消息摘要和执行记录设置。
func (s *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/logs/execution-settings", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, s.Admin.ExecutionSettings(), nil)
	})
	mux.HandleFunc("PUT "+httpapi.Prefix+"/logs/execution-settings", s.updateExecutionSettings)
	mux.HandleFunc("GET "+httpapi.Prefix+"/logs/message-content", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, map[string]bool{"message_content": s.Admin.MessageContent()}, nil)
	})
	mux.HandleFunc("PUT "+httpapi.Prefix+"/logs/message-content", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			MessageContent *bool `json:"message_content"`
		}
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		if request.MessageContent == nil {
			response.Respond(w, nil, problem.Invalid("message_content is required"))
			return
		}

		current, err := s.Admin.SetMessageContent(*request.MessageContent)
		response.Respond(w, map[string]bool{"message_content": current}, err)
	})

	mux.HandleFunc("GET "+httpapi.Prefix+"/logs/recent", s.recentLogs)
	mux.HandleFunc("GET "+httpapi.Prefix+"/logs/history", s.historyLogs)
	mux.HandleFunc("GET "+httpapi.Prefix+"/logs/stream", s.selectLogStream)

	mux.HandleFunc("GET "+httpapi.Prefix+"/logs/levels", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, s.Admin.LogLevels(), nil)
	})

	mux.HandleFunc("PUT "+httpapi.Prefix+"/logs/levels", func(w http.ResponseWriter, r *http.Request) {
		var request logadmin.LevelUpdate
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}

		result, err := s.Admin.UpdateLogLevels(r.Context(), request)
		response.Respond(w, result, err)
	})
}

// recentLogs 从内存缓冲返回匹配筛选条件的近期记录。
func (s *Handler) recentLogs(w http.ResponseWriter, r *http.Request) {
	filter, err := logQuery(r)
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	records := s.Records.Recent(filter.source)
	records = slices.DeleteFunc(records, func(record logging.Record) bool { return !filter.match(record) })
	response.Respond(w, records, nil)
}

// historyLogs 按本地日期读取历史记录并应用请求筛选条件。
func (s *Handler) historyLogs(w http.ResponseWriter, r *http.Request) {
	filter, err := logQuery(r)
	if err != nil {
		response.Respond(w, nil, err)
		return
	}
	query := r.URL.Query()
	field := "date"
	if query.Has("from") || query.Has("to") {
		if query.Has("date") || !query.Has("from") || !query.Has("to") {
			response.Respond(w, nil, problem.Invalid("provide either date or both from and to"))
			return
		}
		field = "from"
	}
	from, err := time.ParseInLocation(logDateLayout, query.Get(field), time.Local)
	if err != nil {
		response.Respond(w, nil, problem.Invalid(field+" must be YYYY-MM-DD: "+err.Error()))
		return
	}
	to := from
	if query.Has("to") {
		to, err = time.ParseInLocation(logDateLayout, query.Get("to"), time.Local)
		if err != nil {
			response.Respond(w, nil, problem.Invalid("to must be YYYY-MM-DD: "+err.Error()))
			return
		}
		if from.After(to) {
			response.Respond(w, nil, problem.Invalid("from must not be later than to"))
			return
		}
	}

	records, err := s.Admin.History(from, to, filter.source, filter.level, filter.trace, query.Has("to"))
	response.Respond(w, records, err)
}

// streamLogs 订阅并流式发送符合筛选条件的日志，请求结束时取消订阅。
func (s *Handler) streamLogs(w http.ResponseWriter, r *http.Request) {
	// 1. 校验筛选条件，订阅日志并刷出 SSE 响应头；退出时取消订阅。
	filter, err := logQuery(r)
	if err != nil {
		response.Respond(w, nil, err)
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel() // handler 因停机或写入失败返回时，取消输出侧订阅。
	stream := s.Records.Subscribe(ctx)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	controller := http.NewResponseController(w)
	if err := controller.Flush(); err != nil {
		return
	}

	// 2. 发送匹配的记录，并保存最后一条已刷出记录的时间。
	var last time.Time
	for {
		select {
		case <-s.Stopping:
			return
		case <-r.Context().Done():
			return
		case record, ok := <-stream:
			if !ok {
				// 请求仍有效时发送回补提示。尚未刷出记录时，时间为零值。
				if r.Context().Err() == nil {
					encoded, err := json.Marshal(last)
					if err != nil {
						slog.Error(fmt.Sprintf("Failed to encode the log stream overflow notification: %v", err), "error", err)
						return
					}
					if _, err := fmt.Fprintf(w, "event: overflow\ndata: %s\n\n", encoded); err != nil {
						return
					}
					_ = controller.Flush()
				}
				return
			}

			if !filter.match(record) {
				continue
			}

			encoded, err := json.Marshal(record)
			if err != nil {
				slog.Error(fmt.Sprintf("Failed to encode a log stream record: %v", err), "error", err)
				return
			}
			if _, err := fmt.Fprintf(w, "event: log\ndata: %s\n\n", encoded); err != nil {
				return
			}
			if err := controller.Flush(); err != nil {
				return
			}
			last = record.Time
		}
	}
}

// updateExecutionSettings 仅更新提交的字段；采集开关和保留期均立即生效。
func (s *Handler) updateExecutionSettings(w http.ResponseWriter, r *http.Request) {
	var patch map[string]json.RawMessage
	if err := response.Decode(r, &patch); err != nil {
		response.Respond(w, nil, err)
		return
	}
	result, err := s.Admin.UpdateExecutionSettings(patch)
	if err == nil && s.Trace != nil {
		s.Trace.Wake()
	}
	response.Respond(w, result, err)
}
