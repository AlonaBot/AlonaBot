package integration

import (
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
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
		slog.Default().WithGroup("provider").WarnContext(c, "trace provider warning")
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
