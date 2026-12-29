package live_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/execution"
	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/api/live"
	"github.com/AlonaBot/AlonaBot/internal/core/auth"
	"github.com/AlonaBot/AlonaBot/internal/core/buttons"
	coreexec "github.com/AlonaBot/AlonaBot/internal/core/execution"
	coreprofile "github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/tool"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

type customAgentFixture struct {
	id string
}

func (a customAgentFixture) PluginID() string              { return a.id }
func (a customAgentFixture) Activated() bool               { return true }
func (a customAgentFixture) Routes() []*pb.RouteDescriptor { return nil }
func (a customAgentFixture) Messages() *i18n.Catalog       { return nil }
func (a customAgentFixture) DefaultLocale() string         { return "" }
func (a customAgentFixture) Call(_ context.Context, req wire.Request) (wire.Response, error) {
	switch req.Target {
	case "svc." + execution.LiveTasksService:
		raw, _ := json.Marshal(execution.LiveTasksResponse{
			Tasks: []execution.LiveTask{{RunID: "run-99", Status: "running", Stage: "waiting_model", PluginID: a.id}},
		})
		return wire.Response{Payload: wire.Payload{
			Encoding:      pb.PayloadEncoding_PAYLOAD_ENCODING_JSON,
			SchemaID:      "github.com/AlonaBot/AlonaBot/contracts/execution.LiveTasksResponse",
			SchemaVersion: execution.SchemaVersion,
			Bytes:         raw,
		}}, nil
	case "svc." + execution.CancelTaskService:
		raw, _ := json.Marshal(execution.CancelTaskResponse{Status: "canceled", Detail: "stopped"})
		return wire.Response{Payload: wire.Payload{
			Encoding:      pb.PayloadEncoding_PAYLOAD_ENCODING_JSON,
			SchemaID:      "github.com/AlonaBot/AlonaBot/contracts/execution.CancelTaskResponse",
			SchemaVersion: execution.SchemaVersion,
			Bytes:         raw,
		}}, nil
	default:
		return wire.Response{Err: &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, SafeMessage: "not found"}}, nil
	}
}
func (a customAgentFixture) SendEvent(context.Context, string, *pb.BusEvent) error { return nil }

// TestLiveTasksAnyRoleAgent 验证管理端实时任务查询与取消接口支持任意第三方 RoleAgent，不再绑定官方组件 ID。
func TestLiveTasksAnyRoleAgent(t *testing.T) {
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
	const customAgentID = "community-agent"
	if err := store.Component.AddInstall(t.Context(), component.Install{
		PluginID: customAgentID, Role: component.RoleAgent, BuildDigest: []byte{},
	}); err != nil {
		t.Fatal(err)
	}
	token, err := auth.InitToken(t.Context(), store.Admin, dir)
	if err != nil {
		t.Fatal(err)
	}
	routes := router.New(router.Options{})
	routes.Attach(customAgentFixture{id: customAgentID}, router.NewCaller(customAgentID, "v1"))
	catalog := tool.New(store, routes, coreprofile.Reader{Store: store}, nil)
	catalog.RegisterInvoke(router.NewMux(), tool.InvokeOptions{Buttons: buttons.New(store.Button, time.Now, time.Minute, nil)})
	authentication := auth.New(store.Admin, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, dir)
	endpoints := http.NewServeMux()
	(&live.Handler{Service: &coreexec.Service{Store: store.Component, Router: routes, Tools: catalog}}).Register(endpoints)
	handler := authentication.Require(endpoints)

	// 1. GET /api/v1/execution/tasks 发现并读取第三方 Agent 任务列表。
	req := httptest.NewRequest(http.MethodGet, "/api/v1/execution/tasks", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list tasks: %d %s", rec.Code, rec.Body.String())
	}
	var listed struct {
		AgentOnline bool                 `json:"agent_online"`
		Tasks       []execution.LiveTask `json:"tasks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if !listed.AgentOnline || len(listed.Tasks) != 1 || listed.Tasks[0].RunID != "run-99" {
		t.Fatalf("unexpected live tasks response: %+v", listed)
	}

	// 2. POST /api/v1/execution/tasks/run-99/cancel 路由至同一第三方 Agent。
	cancelReq := httptest.NewRequest(http.MethodPost, "/api/v1/execution/tasks/run-99/cancel", nil)
	cancelReq.Header.Set("Authorization", "Bearer "+token)
	cancelRec := httptest.NewRecorder()
	handler.ServeHTTP(cancelRec, cancelReq)
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("cancel task: %d %s", cancelRec.Code, cancelRec.Body.String())
	}
	var canceled struct {
		RunID  string `json:"run_id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(cancelRec.Body.Bytes(), &canceled); err != nil {
		t.Fatal(err)
	}
	if canceled.RunID != "run-99" || canceled.Status != "canceled" {
		t.Fatalf("unexpected cancel response: %+v", canceled)
	}
}
