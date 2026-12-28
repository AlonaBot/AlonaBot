package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/diagnostics"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// TestExecutionCaptureIsolation 验证单独关闭一组时，快照和错误都无法绕过采集策略。
func TestExecutionCaptureIsolation(t *testing.T) {
	for _, tc := range []struct {
		capture          settings.ExecutionCapture
		hidden, retained string
	}{
		{settings.ExecutionCapture{Response: true, Tools: true}, "private-input", "private-output"},
		{settings.ExecutionCapture{Context: true, Tools: true}, "private-output", "private-tool"},
		{settings.ExecutionCapture{Context: true, Response: true}, "private-tool", "private-input"},
	} {
		const snapshot = `{"context":"private-input","response":"private-output","arguments":"private-tool","headers":{"Authorization":"Bearer private-secret"},"nested":[{"media_ref":"private-secret"}]}`
		r := execution.Report{Status: "failed", Body: &execution.Body{Context: "private-input", Response: "private-output", Arguments: "private-tool", Request: snapshot, Error: snapshot, Result: `{"output":"private-tool","x-auth-token":"private-secret"}`, Reasoning: "private-output", Delivery: "https://example.org/image?sig=private-secret"}, Preview: "AQ=="}
		diagnostics.FilterExecution(&r, tc.capture)
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		got := string(raw)
		if strings.Contains(got, tc.hidden) || strings.Contains(got, "private-secret") || !strings.Contains(got, tc.retained) || (!tc.capture.Tools && r.Preview != "") {
			t.Fatal(got)
		}
	}
}

type activeTestPlugin struct{ id string }

func (p activeTestPlugin) PluginID() string              { return p.id }
func (p activeTestPlugin) Activated() bool               { return true }
func (p activeTestPlugin) Routes() []*pb.RouteDescriptor { return nil }
func (p activeTestPlugin) Messages() *i18n.Catalog       { return nil }
func (p activeTestPlugin) DefaultLocale() string         { return "" }
func (p activeTestPlugin) Call(context.Context, wire.Request) (wire.Response, error) {
	return wire.Response{}, nil
}
func (p activeTestPlugin) SendEvent(context.Context, string, *pb.BusEvent) error { return nil }

// TestComponentExecutionAndUsageOpen 验证任意在任已安装组件（含普通插件与第三方 Agent）均可上报执行/模型用量并查询当前用户本人用量。
func TestComponentExecutionAndUsageOpen(t *testing.T) {
	dir := t.TempDir()
	store, err := state.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	file, err := settings.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New(router.Options{})
	a := &executionRPC{store: store, current: routes.Caller, capture: file.ExecutionCapture}

	// 安装一个第三方普通插件与一个第三方 Agent（均非官方组件 ID）。
	callers := make(map[string]router.Caller, 2)
	for _, install := range []component.Install{
		{PluginID: "third-party-plugin", Role: component.RolePlugin, BuildDigest: []byte{}},
		{PluginID: "community-agent", Role: component.RoleAgent, BuildDigest: []byte{}},
	} {
		if err := store.Component.AddInstall(t.Context(), install); err != nil {
			t.Fatal(err)
		}
		c := router.NewCaller(install.PluginID, "v1")
		callers[install.PluginID] = c
		routes.Attach(activeTestPlugin{id: install.PluginID}, c)
	}

	parent := &router.Invocation{
		ProfileID: "default",
		Event: &pb.Event{
			Actor: &pb.Actor{AdapterInstanceId: "tg-main", ExternalUserId: "user-42"},
		},
		DefaultTarget: &pb.Target{AdapterInstanceId: "tg-main", ChatId: "chat-7"},
	}
	ctx := wire.WithTraceID(t.Context(), []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})

	inputTok, outputTok := 120, 45
	for _, tc := range []struct {
		id       string
		pluginID string
		model    string
	}{
		{id: "req-plugin", pluginID: "third-party-plugin", model: "deepseek-chat"},
		{id: "req-agent", pluginID: "community-agent", model: "claude-sonnet-4"},
	} {
		raw, err := json.Marshal(execution.Report{
			ID:          tc.id,
			RunID:       "run-" + tc.id,
			Stage:       "model",
			Status:      "succeeded",
			StartedAtMS: 1000,
			DurationMS:  320,
			Attempt: &execution.Attempt{
				TargetProvider: "custom",
				TargetModel:    tc.model,
				Provider:       "custom",
				Model:          tc.model,
				InputTokens:    &inputTok,
				OutputTokens:   &outputTok,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		in := &wire.Inbound{
			ParentCallID: 1,
			ParentAttach: parent,
			Payload: wire.Payload{
				Encoding:      pb.PayloadEncoding_PAYLOAD_ENCODING_JSON,
				SchemaID:      executionSchema + "Report",
				SchemaVersion: executionVersion,
				Bytes:         raw,
			},
		}
		resp := a.recordExecution(ctx, callers[tc.pluginID], in)
		if resp.Err != nil {
			t.Fatalf("%s recordExecution: %v", tc.pluginID, resp.Err)
		}
	}

	// 普通插件在活跃父调用中查询当前用户本人用量，可汇总上述两条记录。
	reqBytes, err := json.Marshal(execution.UsageRequest{FromMS: 0, ToMS: 5000})
	if err != nil {
		t.Fatal(err)
	}
	usageIn := &wire.Inbound{
		ParentCallID: 1,
		ParentAttach: parent,
		Payload: wire.Payload{
			Encoding:      pb.PayloadEncoding_PAYLOAD_ENCODING_JSON,
			SchemaID:      executionSchema + "UsageRequest",
			SchemaVersion: executionVersion,
			Bytes:         reqBytes,
		},
	}
	resp := a.queryUsage(ctx, callers["third-party-plugin"], usageIn)
	if resp.Err != nil {
		t.Fatalf("queryUsage by plugin: %v", resp.Err)
	}
	var got execution.UsageResponse
	if err := json.Unmarshal(resp.Payload.Bytes, &got); err != nil {
		t.Fatal(err)
	}
	if got.Requests != 2 || got.Tokens.Input != 240 || got.Tokens.Output != 90 {
		t.Fatalf("unexpected usage summary: %+v", got)
	}

	// 未安装组件或旧代次 Session 仍被拒绝。
	stale := a.queryUsage(ctx, router.NewCaller("third-party-plugin", "stale"), usageIn)
	if stale.Err.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("stale caller: got %v, want PERMISSION_DENIED", stale.Err)
	}
	uninstalled := a.queryUsage(ctx, router.NewCaller("unknown-plugin", "v1"), usageIn)
	if uninstalled.Err.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("uninstalled caller: got %v, want PERMISSION_DENIED", uninstalled.Err)
	}
}
