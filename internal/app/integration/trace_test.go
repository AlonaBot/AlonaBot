package integration

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	_ "modernc.org/sqlite"
)

// TestTraceAtWarn 验证无 INFO 日志时仍持久化完整调用树，并将组件 WARN 关联到真实服务步骤。
func TestTraceAtWarn(t *testing.T) {
	caller := sdk.NewPlugin()
	provider := sdk.NewPlugin()
	service := rpc.JSON[hop, hopResult]("trace-provider/run")
	caller.Command("trace").Handle(func(c *sdk.CommandContext) error {
		c.StopPropagation()
		return c.Continue(func(c *sdk.ContinuationContext) error {
			_, err := service.Call(c, hop{Mode: "sensitive-trace-input"})
			return err
		})
	})
	provider.RPC(service).Access(rpc.AccessPublic).Handle(func(c *sdk.RPCContext, _ hop) (hopResult, error) {
		slog.Default().WithGroup("provider").Warn("trace provider warning")
		_, err := c.Send(message.Text("trace reply"))
		return hopResult{Value: "sensitive-trace-output"}, err
	})
	resources := componentresources.Resources{ServiceSchemas: map[string][]byte{
		schemaID[hop]():       []byte(`{"type":"object","properties":{"mode":{"type":"string"}}}`),
		schemaID[hopResult](): []byte(`{"type":"object","properties":{"value":{"type":"string"}}}`),
	}}
	b := boot(t, setup{settings: map[string]any{"log": map[string]any{
		"level":   "warn",
		"sources": map[string]any{"trace-caller": "warn", "trace-provider": "warn"},
	}}, components: []development.Component{
		native("trace-caller", caller, resources),
		native("trace-provider", provider, resources),
	}})

	result := b.say("alice", "/trace")
	if got := replies(result); len(got) != 1 || got[0] != "trace reply" || len(result.TraceIDs) != 1 {
		t.Fatalf("trace invocation: replies=%v, traces=%v", got, result.TraceIDs)
	}
	b.stop()

	db, err := sql.Open("sqlite", "file:"+filepath.Join(b.dir, "logs", "trace.sqlite")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})

	var parent string
	for _, expected := range []struct{ category, operation string }{
		{"command", "command.dispatch"},
		{"command", "handler.run"},
		{"continuation", "core.continuation.start"},
		{"service", "service.call"},
		{"send", "core.send"},
	} {
		var span, actualParent, status string
		err := db.QueryRow(`SELECT span_id, coalesce(parent_span_id,''), status FROM spans
			WHERE trace_id=? AND category=? AND operation=?`, result.TraceIDs[0], expected.category, expected.operation).Scan(&span, &actualParent, &status)
		if err != nil || status != "succeeded" || actualParent != parent {
			t.Fatalf("step %v: parent=%q, want=%q, status=%q, err=%v", expected, actualParent, parent, status, err)
		}

		if expected.category == "service" {
			var recordID string
			err := db.QueryRow(`SELECT record_id FROM log_locations WHERE trace_id=? AND span_id=? AND source='trace-provider' AND level=?`,
				result.TraceIDs[0], span, slog.LevelWarn).Scan(&recordID)
			if err != nil || recordID == "" {
				t.Fatalf("provider log location: id=%q, err=%v", recordID, err)
			}
		}
		parent = span
	}
}

// TestTraceQueryAndResume 经真实命令验证管理列表、步骤、日志与首屏断点续传。
func TestTraceQueryAndResume(t *testing.T) {
	// 1. 记录命令发生前的快照水位，再通过实际平台入口发起命令。
	plugin := sdk.NewPlugin()
	plugin.Command("inspect").Handle(func(*sdk.CommandContext) error {
		slog.Warn("The command reached its trace inspection step.")
		return nil
	})
	b := boot(t, setup{components: []development.Component{native("trace-inspection", plugin, componentresources.Resources{})}})
	const list = "/api/v2/logs/query?view=trace&level=warn"
	start := read[struct {
		Resume string `json:"resume_cursor"`
	}](b, list)
	result := b.say("alice", "/inspect")
	if len(result.TraceIDs) != 1 || start.Resume == "" {
		t.Fatalf("start=%+v invocation=%+v", start, result)
	}
	id := result.TraceIDs[0]
	recent := read[[]logging.Record](b, "/api/v2/logs/recent?source=core")
	summaries := 0
	for _, log := range recent {
		if log.TraceID == id && log.Level == slog.LevelInfo && log.Attrs["route_id"] == "cmd.inspect" {
			summaries++
			if !strings.HasPrefix(log.Message, "Command cmd.inspect handled by component trace-inspection: ok (") || log.Attrs["plugin_id"] != "trace-inspection" || log.Attrs["result"] != "ok" || log.Attrs["duration_ms"] == nil {
				t.Fatalf("command summary = %+v", log)
			}
		}
	}
	if summaries != 1 {
		t.Fatalf("command summary count = %d for trace %s, want 1", summaries, id)
	}

	// 2. 等待查询看到实际文件位置，锁定步骤并读取该步的原始输出。
	var record struct {
		RecordID string `json:"record_id"`
		SpanID   string `json:"span_id"`
	}
	eventually(t, "the command trace and its retained warning", func() bool {
		page := read[struct {
			Rows []struct {
				Trace *struct {
					ID string `json:"trace_id"`
				} `json:"trace"`
			} `json:"rows"`
		}](b, list)
		if !slices.ContainsFunc(page.Rows, func(row struct {
			Trace *struct {
				ID string `json:"trace_id"`
			} `json:"trace"`
		}) bool {
			return row.Trace != nil && row.Trace.ID == id
		}) {
			return false
		}
		detail := read[struct {
			Root *struct {
				ID string `json:"span_id"`
			} `json:"root_span"`
			Content string `json:"content_state"`
		}](b, "/api/v2/traces/"+id)
		if detail.Root == nil || detail.Content != "disabled" {
			return false
		}
		steps := read[struct {
			Spans []struct {
				ID     string `json:"span_id"`
				Parent string `json:"parent_span_id"`
			} `json:"spans"`
		}](b, "/api/v2/traces/"+id+"/spans")
		if len(steps.Spans) != 1 || steps.Spans[0].Parent != detail.Root.ID {
			return false
		}
		var logs struct {
			Logs []struct {
				RecordID string `json:"record_id"`
				SpanID   string `json:"span_id"`
				Message  string `json:"message"`
			} `json:"logs"`
		}
		response, raw := b.request(http.MethodGet, "/api/v2/traces/"+id+"/logs", nil)
		if response.StatusCode == http.StatusServiceUnavailable {
			return false
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("trace logs returned %s: %s", response.Status, raw)
		}
		if err := json.Unmarshal(raw, &logs); err != nil {
			t.Fatal(err)
		}
		coreSummaries := 0
		for _, log := range logs.Logs {
			if strings.HasPrefix(log.Message, "Command cmd.inspect handled by component trace-inspection: ok (") && log.RecordID != "" && log.SpanID == detail.Root.ID {
				coreSummaries++
			}
			if log.Message == "The command reached its trace inspection step." && log.RecordID != "" && log.SpanID == steps.Spans[0].ID {
				record.RecordID, record.SpanID = log.RecordID, log.SpanID
			}
		}
		return coreSummaries == 1 && record.RecordID != ""
	})

	// 3. 从初次快照建立真实 SSE 连接，核对已经追加的同一条记录。
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, b.client.URL+"/api/v2/logs/stream?format=trace&cursor="+url.QueryEscape(start.Resume), nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = b.client.Host
	request.Header.Set("Authorization", "Bearer "+b.client.Token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := response.Body.Close(); err != nil {
			t.Error(err)
		}
	}()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream returned %s", response.Status)
	}
	scanner := bufio.NewScanner(response.Body)
	var event, position string
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
			position = ""
		case strings.HasPrefix(line, "id: "):
			position = strings.TrimPrefix(line, "id: ")
		case event == "log" && strings.HasPrefix(line, "data: "):
			var log struct {
				RecordID string `json:"record_id"`
				TraceID  string `json:"trace_id"`
				SpanID   string `json:"span_id"`
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &log); err != nil {
				t.Fatal(err)
			}
			if log.RecordID == record.RecordID {
				if position == "" || log.TraceID != id || log.SpanID != record.SpanID {
					t.Fatalf("resumed log %+v at %q", log, position)
				}
				return
			}
		}
	}
	t.Fatalf("resumed stream omitted log %s: %v", record.RecordID, scanner.Err())
}

// TestCommandLogLevels 经真实 SDK 匹配器与规则验证普通探测只记 DEBUG，命中的路径命令只记一条 INFO。
func TestCommandLogLevels(t *testing.T) {
	plugin := sdk.NewPlugin()
	plugin.Command("quiet").Rule(func(*sdk.RuleContext) (bool, error) { return false, nil }).Handle(func(*sdk.CommandContext) error {
		t.Error("unmatched handler ran")
		return nil
	})
	plugin.Command("loud").Handle(func(*sdk.CommandContext) error { return nil })
	plugin.Keyword("probe").ID("keyword").Handle(func(*sdk.MessageContext) error { return nil })
	plugin.Regex("probe").ID("regex").Handle(func(*sdk.RegexContext) error { return nil })
	plugin.StartsWith("probe").ID("prefix").Handle(func(*sdk.MessageContext) error { return nil })
	plugin.EndsWith("probe").ID("suffix").Handle(func(*sdk.MessageContext) error { return nil })
	plugin.FullMatch("probe").ID("full").Handle(func(*sdk.MessageContext) error { return nil })
	plugin.Raw().ID("raw").Rule(func(c *sdk.RuleContext) (bool, error) { return c.Text() == "probe", nil }).Handle(func(*sdk.MessageContext) error { return nil })
	b := boot(t, setup{settings: map[string]any{"log": map[string]any{"level": "debug"}},
		components: []development.Component{native("log-probe", plugin, componentresources.Resources{})}})
	for _, input := range []string{"probe", "/quiet", "/loud"} {
		b.say("alice", input)
	}
	recent := read[[]logging.Record](b, "/api/v2/logs/recent?source=core")
	counts := map[string]int{}
	for _, log := range recent {
		if log.Attrs["plugin_id"] != "log-probe" || !strings.HasPrefix(log.Message, "Command ") {
			continue
		}
		route, ok := log.Attrs["route_id"].(string)
		if !ok {
			t.Fatalf("command log omitted route: %+v", log)
		}
		want := slog.LevelDebug
		if route == "cmd.loud" {
			want = slog.LevelInfo
		}
		if log.Level != want || log.TraceID == "" || log.Attrs["duration_ms"] == nil || log.Attrs["result"] != "ok" {
			t.Fatalf("command log = %+v, want level %s with trace and summary", log, want)
		}
		counts[route]++
	}
	for _, route := range []string{"cmd.quiet", "cmd.loud", "keyword", "regex", "prefix", "suffix", "full", "raw"} {
		if counts[route] != 1 {
			t.Fatalf("command %s logged %d summaries, want 1", route, counts[route])
		}
	}
}
