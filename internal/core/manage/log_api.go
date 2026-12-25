package manage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

const logDateLayout = "2006-01-02"

type logLevels struct {
	Global  string            `json:"global"`
	Sources map[string]string `json:"sources"`
}

type logLevelUpdate struct {
	Global  *string           `json:"global"`
	Sources map[string]string `json:"sources"`
}

type logFilter struct {
	source string
	level  slog.Level
	trace  string
}

// parseLogLevel 解析管理 API 的级别名，仅来源级别允许继承。
func parseLogLevel(value string, source bool) (slog.Level, error) {
	switch value {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	case "critical":
		return logging.LevelCritical, nil
	case "off":
		if source {
			return logging.LevelOff, nil
		}
	case "inherit":
		if source {
			return 0, nil
		}
	}
	return 0, invalid("invalid log level: " + value)
}

// logQuery 解析日志来源、级别和 Trace 筛选条件。
func logQuery(r *http.Request) (logFilter, error) {
	query := r.URL.Query()
	level := query.Get("level")
	if level == "" {
		level = "debug"
	}
	parsed, err := parseLogLevel(level, false)
	return logFilter{source: query.Get("source"), level: parsed, trace: query.Get("trace")}, err
}

// match 检查记录是否满足来源、最低日志级别和 Trace 条件。
func (f logFilter) match(record logging.Record) bool {
	return (f.source == "" || f.source == record.Source) && record.Level >= f.level && (f.trace == "" || f.trace == record.TraceID)
}

// logRoutes 注册近期、历史与实时日志，以及日志级别、消息摘要和执行记录设置。
func (s *Service) logRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/logs/execution-settings", func(w http.ResponseWriter, r *http.Request) { respond(w, s.executionSettings(), nil) })
	mux.HandleFunc("PUT "+adminapi.Prefix+"/logs/execution-settings", s.updateExecutionSettings)
	mux.HandleFunc("GET "+adminapi.Prefix+"/logs/message-content", func(w http.ResponseWriter, r *http.Request) {
		respond(w, map[string]bool{"message_content": s.opt.Settings.Settings().LogMessageContent}, nil)
	})
	mux.HandleFunc("PUT "+adminapi.Prefix+"/logs/message-content", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			MessageContent *bool `json:"message_content"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		if request.MessageContent == nil {
			respond(w, nil, invalid("message_content is required"))
			return
		}

		s.logs.Lock()
		defer s.logs.Unlock()
		err := s.opt.Settings.Update(func(doc *settings.Document) error {
			return doc.Set([]string{"log", "message_content"}, *request.MessageContent)
		})
		current := s.opt.Settings.Settings().LogMessageContent
		respond(w, map[string]bool{"message_content": current}, err)
	})

	mux.HandleFunc("GET "+adminapi.Prefix+"/logs/recent", s.recentLogs)
	mux.HandleFunc("GET "+adminapi.Prefix+"/logs/history", s.historyLogs)
	mux.HandleFunc("GET "+adminapi.Prefix+"/logs/stream", s.selectLogStream)

	mux.HandleFunc("GET "+adminapi.Prefix+"/logs/levels", func(w http.ResponseWriter, r *http.Request) {
		s.logs.Lock()
		result := s.logLevels()
		s.logs.Unlock()
		respond(w, result, nil)
	})

	mux.HandleFunc("PUT "+adminapi.Prefix+"/logs/levels", func(w http.ResponseWriter, r *http.Request) {
		var request logLevelUpdate
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}

		result, err := s.updateLogLevels(r.Context(), request)
		respond(w, result, err)
	})
}

// recentLogs 从内存缓冲返回匹配筛选条件的近期记录。
func (s *Service) recentLogs(w http.ResponseWriter, r *http.Request) {
	filter, err := logQuery(r)
	if err != nil {
		respond(w, nil, err)
		return
	}
	records := s.opt.Logs.Recent(filter.source)
	records = slices.DeleteFunc(records, func(record logging.Record) bool { return !filter.match(record) })
	respond(w, records, nil)
}

// historyLogs 按本地日期读取历史记录并应用请求筛选条件。
func (s *Service) historyLogs(w http.ResponseWriter, r *http.Request) {
	filter, err := logQuery(r)
	if err != nil {
		respond(w, nil, err)
		return
	}
	query := r.URL.Query()
	field := "date"
	if query.Has("from") || query.Has("to") {
		if query.Has("date") || !query.Has("from") || !query.Has("to") {
			respond(w, nil, invalid("provide either date or both from and to"))
			return
		}
		field = "from"
	}
	from, err := time.ParseInLocation(logDateLayout, query.Get(field), time.Local)
	if err != nil {
		respond(w, nil, invalid(field+" must be YYYY-MM-DD: "+err.Error()))
		return
	}
	to := from
	if query.Has("to") {
		to, err = time.ParseInLocation(logDateLayout, query.Get("to"), time.Local)
		if err != nil {
			respond(w, nil, invalid("to must be YYYY-MM-DD: "+err.Error()))
			return
		}
		if from.After(to) {
			respond(w, nil, invalid("from must not be later than to"))
			return
		}
	}

	records, err := logging.Query(filepath.Join(filepath.Dir(s.opt.Packages), "logs"), from, to, filter.source, filter.level, filter.trace)
	if query.Has("to") {
		slices.SortStableFunc(records, func(a, b logging.Record) int { return a.Time.Compare(b.Time) })
	}
	respond(w, records, err)
}

// streamLogs 订阅并流式发送符合筛选条件的日志，请求结束时取消订阅。
func (s *Service) streamLogs(w http.ResponseWriter, r *http.Request) {
	// 1. 校验筛选条件，订阅日志并刷出 SSE 响应头；退出时取消订阅。
	filter, err := logQuery(r)
	if err != nil {
		respond(w, nil, err)
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel() // handler 因停机或写入失败返回时，取消输出侧订阅。
	stream := s.opt.Logs.Subscribe(ctx)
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
		case <-s.opt.Stopping:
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

// logLevels 在 s.logs 下读取有效全局值和文件中的来源覆盖。
func (s *Service) logLevels() logLevels {
	sources := s.opt.Settings.Settings().LogSources
	if sources == nil {
		sources = map[string]string{}
	}
	global := s.opt.Logs.Levels().Source("")
	text := strings.ToLower(global.String())
	if global == logging.LevelCritical {
		text = "critical"
	}
	return logLevels{Global: text, Sources: sources}
}

// updateLogLevels 校验并保存级别设置，再同步实际运行级别。
func (s *Service) updateLogLevels(ctx context.Context, request logLevelUpdate) (logLevels, error) {
	// 1. 校验请求中的全局级别及来源覆盖，拒绝不合法的组件 ID 或级别。
	if request.Global != nil {
		if _, err := parseLogLevel(*request.Global, false); err != nil {
			return logLevels{}, err
		}
	}
	for id, value := range request.Sources {
		if _, err := validate.PluginID(id); err != nil {
			return logLevels{}, invalid(err.Error())
		}
		if _, err := parseLogLevel(value, true); err != nil {
			return logLevels{}, err
		}
	}

	// 2. 在同一日志锁内提交设置、更新内存阈值并发送通知，防止后到的请求被旧通知覆盖。
	s.logs.Lock()
	defer s.logs.Unlock()
	before := s.opt.Settings.Settings()
	saveErr := s.opt.Settings.Update(func(doc *settings.Document) error {
		if request.Global != nil {
			if err := doc.Set([]string{"log", "level"}, *request.Global); err != nil {
				return err
			}
		}
		for id, value := range request.Sources {
			if err := doc.Set([]string{"log", "sources", id}, value); err != nil {
				return err
			}
		}
		return nil
	})
	return s.applyLogLevels(ctx, request, before, saveErr)
}

// applyLogLevels 根据设置的实际提交结果更新运行日志级别和来源覆盖，保留保存或同步错误。
func (s *Service) applyLogLevels(ctx context.Context, request logLevelUpdate, before settings.Settings, saveErr error) (logLevels, error) {
	// 1. 判断本次保存是否发布了设置。
	current := s.opt.Settings.Settings()

	// File.Update 的目录同步错误明确标示提交后失败；同值写回也可能提交并替换本次启动覆盖。
	committed := saveErr == nil || strings.HasPrefix(saveErr.Error(), "settings saved but directory sync failed:")
	if !committed && reflect.DeepEqual(before.LogSources, current.LogSources) && before.LogLevel == current.LogLevel {
		return s.logLevels(), saveErr
	}

	// 2. 同步运行阈值。同一快照中的全部来源一起生效，保留未显式设置的开发来源 debug。
	levels := s.opt.Logs.Levels()
	globalChanged := request.Global != nil || before.LogLevel != current.LogLevel
	if globalChanged {
		levels.SetGlobal(current.LogLevel)
	}

	for id := range before.LogSources {
		if _, exists := current.LogSources[id]; !exists {
			levels.InheritSource(id)
		}
	}
	for id, value := range current.LogSources {
		if value == "inherit" {
			levels.InheritSource(id)
			continue
		}
		level, _ := parseLogLevel(value, true)
		levels.SetSource(id, level)
	}
	for id := range s.opt.Development {
		if _, exists := current.LogSources[id]; !exists {
			levels.SetSource(id, slog.LevelDebug)
		}
	}

	// 3. 汇总并按 ID 排序可能受影响的来源，通知实际受影响的组件并保留各项错误。
	installs, err := s.opt.Store.Component.Installs(ctx)
	resultErr := errors.Join(saveErr, err)
	if err != nil {
		return s.logLevels(), resultErr
	}
	ids := map[string]bool{}
	for _, install := range installs {
		if !install.Uninstalled {
			ids[install.PluginID] = true
		}
	}
	for id := range request.Sources {
		ids[id] = true
	}
	for id := range s.opt.Development {
		ids[id] = true
	}
	ordered := make([]string, 0, len(ids))
	for id := range ids {
		ordered = append(ordered, id)
	}
	slices.Sort(ordered)

	for _, id := range ordered {
		// 单独来源修改只通知该来源；全局更新只额外通知实际继承来源。
		// 前后快照中配置发生变化的来源也须通知。
		_, explicitlyChanged := request.Sources[id]
		configured, explicit := current.LogSources[id]
		_, development := s.opt.Development[id]
		inherited := configured == "inherit" || (!explicit && !development)
		if !explicitlyChanged && (!globalChanged || !inherited) && before.LogSources[id] == configured {
			continue
		}

		if err := s.opt.Components.NotifyLogLevel(ctx, id, logging.ProtoLevel(levels.Source(id))); err != nil {
			slog.Error(fmt.Sprintf("Failed to notify component %s of its new log level: %v", id, err), "plugin_id", id, "error", err)
			resultErr = errors.Join(resultErr, fmt.Errorf("notify log level for %s: %w", id, err))
		}
	}
	return s.logLevels(), resultErr
}

// executionSettings 返回同一配置快照中的采集开关和保留天数。
func (s *Service) executionSettings() map[string]any {
	current := s.opt.Settings.Settings()
	return map[string]any{
		"capture_context": current.Capture.Context, "capture_response": current.Capture.Response, "capture_tools": current.Capture.Tools,
		"execution_max_age_days": current.Retention.Execution, "body_max_age_days": current.Retention.Body, "preview_max_age_days": current.Retention.Preview,
	}
}

// updateExecutionSettings 仅更新提交的字段；采集开关和保留期均立即生效。
func (s *Service) updateExecutionSettings(w http.ResponseWriter, r *http.Request) {
	// 1. 以返回字段为白名单，拒绝空值和非正整数天数。
	var patch map[string]json.RawMessage
	if err := decode(r, &patch); err != nil {
		respond(w, nil, err)
		return
	}
	if len(patch) == 0 {
		respond(w, nil, invalid("at least one execution setting is required"))
		return
	}
	fields := s.executionSettings()
	for key, raw := range patch {
		switch fields[key].(type) {
		case bool:
			var value *bool
			if json.Unmarshal(raw, &value) != nil || value == nil {
				respond(w, nil, invalid(key+" must be a boolean"))
				return
			}
		case int:
			var days int
			if json.Unmarshal(raw, &days) != nil || days <= 0 {
				respond(w, nil, invalid(key+" must be a positive integer"))
				return
			}
		default:
			respond(w, nil, invalid("unknown execution setting: "+key))
			return
		}
	}

	// 2. 一次写入全部变更，返回提交后的完整设置。
	s.logs.Lock()
	defer s.logs.Unlock()
	err := s.opt.Settings.Update(func(doc *settings.Document) error {
		for key, value := range patch {
			if err := doc.Set([]string{"log", key}, value); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && s.opt.Trace != nil {
		s.opt.Trace.Wake()
	}
	respond(w, s.executionSettings(), err)
}
