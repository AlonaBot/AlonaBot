//go:build unix

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/manage"
	"github.com/AlonaBot/AlonaBot/internal/core/runtime"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	"google.golang.org/protobuf/proto"
)

// TestProfileSessionAccess 经管理 API、真实 Adapter/插件 Session 和 Core 路由验证入出站准入。
func TestProfileSessionAccess(t *testing.T) {
	h := pipelineWithPlugin(t, "session-access")
	ctx := t.Context()
	token, err := adminauth.InitToken(ctx, h.store, h.dir)
	if err != nil {
		t.Fatal(err)
	}
	auth := adminauth.New(h.store, time.Now, &url.URL{Scheme: "http", Host: "localhost"}, h.dir)
	handler := manage.New(manage.Options{Store: h.store, Settings: h.assembly.settings, Router: h.assembly.router}).Handler(auth)
	const path = "/api/v1/profiles/limited/session-access"
	request := func(method, body, want string) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != want {
			t.Fatalf("%s %s: got %d %s, want 200 %s", method, path, w.Code, w.Body.String(), want)
		}
	}
	if err := h.store.CreateProfile(ctx, state.Profile{ID: "limited", Name: "Limited", Color: "red"}, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := h.store.AssignProfile(ctx, pipelineInstanceID, "", "limited"); err != nil {
		t.Fatal(err)
	}
	const session = "loop:group#topic"
	request(http.MethodGet, "", `{"mode":"all","sessions":[]}`)

	send := &pb.SendRequest{
		To:    &pb.Target{AdapterId: "loop", AdapterInstanceId: pipelineInstanceID, AccountId: pipelineAccountID, ChatId: "group", ThreadId: proto.String("topic")},
		Chain: &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "proactive"}}}}},
	}
	encoded, err := proto.Marshal(send)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, mode, listed, assignment string
		allowed                        bool
	}{
		{name: "default", allowed: true},
		{name: "allow_unlisted", mode: "allow", listed: "loop:group"},
		{name: "allow_listed", mode: "allow", listed: session, allowed: true},
		{name: "deny_listed", mode: "deny", listed: session},
		{name: "session_assignment_wins", assignment: "default", allowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.mode != "" {
				body := fmt.Sprintf(`{"mode":%q,"sessions":[{"instance":%q,"session":%q}]}`, tc.mode, pipelineInstanceID, tc.listed)
				request(http.MethodPut, body, "{}")
				request(http.MethodGet, "", body)
			}
			if tc.assignment != "" {
				if err := h.store.AssignProfile(ctx, pipelineInstanceID, session, tc.assignment); err != nil {
					t.Fatal(err)
				}
			}
			before := len(h.snapshot())
			h.inject(pipelineInput{Text: "/echo incoming", User: "alice"})
			h.idle()
			h.inject(pipelineInput{Text: "event", User: "alice"})
			h.idle()
			var want []string
			if tc.allowed {
				want = []string{"pre:/echo incoming", "handler:/echo incoming", "pre:event", "handler:event"}
			}
			if got := pipelineStages(h.snapshot()[before:], "pre", "handler"); !reflect.DeepEqual(got, want) {
				t.Fatalf("incoming dispatch = %v, want %v", got, want)
			}
			before = len(h.snapshot())
			response := h.assembly.mux.For(h.components["pipeline"].caller)(ctx, &wire.Inbound{Target: wire.ServiceSend,
				Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(send), SchemaVersion: 1, Bytes: encoded}})
			got := pipelineStages(h.snapshot()[before:], "send")
			if tc.allowed {
				if response.Err != nil || !reflect.DeepEqual(got, []string{"send:proactive"}) {
					t.Fatalf("proactive send = %v, %v", got, response.Err)
				}
			} else if response.Err.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED || len(got) != 0 {
				t.Fatalf("denied proactive send = %v, %v", got, response.Err)
			}
		})
	}
}

// TestProfileOversizeNotificationRepliesBeforeClosing 验证通知整帧超限时，真实 Session 先回复已提交结果，再带原原因退出。
func TestProfileOversizeNotificationRepliesBeforeClosing(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	ctx, cancel := context.WithTimeout(t.Context(), pipelineTimeout)
	t.Cleanup(cancel)

	// 1. 由 Core 启动开发插件，取得真实 SDK 上下文和 Runtime 持有的 Session。
	const pluginID, profileID = "pipeline", "limited"
	plugin := sdk.NewPlugin()
	ready := make(chan context.Context, 1)
	plugin.OnReady(func(ctx context.Context) error {
		ready <- context.WithoutCancel(ctx)
		return nil
	})
	component := development.PluginComponent(plugin).WithResources(componentresources.Binding{Resources: componentresources.Resources{
		Manifest:     []byte("id: " + pluginID + "\nname: Profile test\nversion: 1.0.0\nsource: test/profile\nrole: plugin\n"),
		ConfigSchema: []byte(`{"padding":{"type":"string","profile":true},"value":{"type":"string","profile":true}}`),
	}})
	dir := t.TempDir()
	listen := "127.0.0.1:0"
	core, err := Start(ctx, Options{DataDir: dir, Listen: &listen, Components: []runtime.DevelopmentSource{component.Resolve}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = core.Wait() // 预期断链的退出原因在下方单独断言。
	})
	instance := core.assembly.runtime.Instance(pluginID)

	// 2. 预置覆盖，使改写后的有效 JSON 恰好达到预算，通知封装后才超帧。
	if err := core.store.CreateProfile(ctx, state.Profile{ID: profileID, Name: "Limited", Color: "red"}, "", nil); err != nil {
		t.Fatal(err)
	}
	const emptyPadding = `{"limited":{"padding":"","value":"new"}}`
	padding := json.RawMessage(`"` + strings.Repeat("x", wire.MaxFrame-len(emptyPadding)) + `"`)
	if err := core.store.PatchProfilePlugin(ctx, profileID, pluginID, nil, map[string]json.RawMessage{"padding": padding, "value": json.RawMessage(`"a"`)}, nil); err != nil {
		t.Fatal(err)
	}

	// 3. 经生产管理服务改写覆盖，核对 SDK 收到结果和错误、原 Session 随后关闭。
	grant, finish := core.assembly.http.AdminGrants.Issue(pluginID, instance.GenerationID)
	defer finish()
	request := &pb.ProfileReplaceFieldRequest{Path: "value", OldValueJson: `"a"`, NewValueJson: `"new"`, AdminGrant: grant}
	deadline, _ := ctx.Deadline()
	callCtx, stopCall := context.WithDeadline(<-ready, deadline)
	defer stopCall()
	result, callErr := rpc.Proto[*pb.ProfileReplaceFieldRequest, *pb.ProfileReplaceFieldResponse](wire.ServiceProfileReplaceField).Call(callCtx, request)
	if len(result.GetUpdatedProfiles()) != 1 || result.GetUpdatedProfiles()[0].GetId() != profileID ||
		callErr == nil || !strings.Contains(callErr.Error(), wire.ErrFrameTooLarge.Error()) {
		t.Fatalf("partial success: %v, %v", result, callErr)
	}
	select {
	case <-instance.Session.Done():
		if err := instance.Session.Err(); !errors.Is(err, wire.ErrFrameTooLarge) {
			t.Fatalf("session close cause: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("session remained open after writing the response")
	}

	// 4. 开发插件断链会触发 Core 停机；重开状态库确认已提交的覆盖仍在。
	if err := core.Wait(); !errors.Is(err, io.EOF) || !strings.Contains(err.Error(), "component "+pluginID+" exited before core shutdown") {
		t.Fatalf("core shutdown after session close: %v", err)
	}
	store, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	}()
	snapshot, err := store.Profiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range snapshot.Overrides {
		if row.ProfileID == profileID && row.PluginID == pluginID && row.Path == "value" && row.Value == `"new"` {
			return
		}
	}
	t.Fatal("committed value is missing from the state store")
}
