//go:build unix

package remote_test

import (
	"strconv"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter/remote"
	"github.com/AlonaBot/AlonaBot/internal/core/message"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/supervisor"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// TestBoundPlatformAction 经真实 Adapter 和 SQLite 验证动作回执、许可撤销、作用域与可信默认目标。
func TestBoundPlatformAction(t *testing.T) {
	// 1. 启动两个场景共用的 Adapter，验证实际发送到实例的动作数。
	ctx := t.Context()
	store, spec, _ := setup(t)
	spec.ExtraEnv[helperEnv] = "actions"
	registry := adapter.NewRegistry()
	process := remote.New(remote.Options{AdapterID: "loop", PluginID: spec.PluginID, Store: store.Chat, Registry: registry, Sink: &eventSink{}, Menus: &eventSink{}})
	mux := router.NewMux()
	bindAdapterServices(mux, process)
	service := message.New(registry, router.New(router.Options{}), policy.New(store), nil, nil, tune.Defaults().RequestTimeout, nil)
	mux.Handle(wire.ServiceAction, service.Action)
	mux.Handle(wire.ServiceAdapterDiscover, service.Discover)
	caller := router.NewCaller(spec.PluginID, spec.GenerationID)
	spec.Handler = mux.For(caller)
	running, err := supervisor.Launch(ctx, store.Component, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if result := running.Stop(time.Now(), pb.StopReason_STOP_REASON_DISABLE); result.Err != nil {
			t.Error(result.Err)
		}
	})
	if err := process.Bind(ctx, running.Instance, caller); err != nil {
		t.Fatal(err)
	}
	if err := process.StartInstance(ctx, "one", []byte(`{"account":"a"}`)); err != nil {
		t.Fatal(err)
	}

	actionCount := func(t *testing.T, id string) int {
		t.Helper()
		instance, _ := registry.Get(id)
		result, safe := instance.Send(ctx, &pb.Target{AdapterId: "loop", AdapterInstanceId: id, ChatId: "other:chat"}, &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "action-count"}}}}})
		if safe != nil || len(result.GetPlatformMessageIds()) != 1 {
			t.Fatalf("instance=%s result=%v error=%v", id, result, safe)
		}
		count, err := strconv.Atoi(result.PlatformMessageIds[0])
		if err != nil {
			t.Fatal(err)
		}
		return count
	}
	assertActionDelta := func(t *testing.T, id string, before, want int) {
		t.Helper()
		if got := actionCount(t, id) - before; got != want {
			t.Fatalf("instance=%s action count delta=%d want=%d", id, got, want)
		}
	}

	// 2. 验证会话实例成功接收动作，撤销权限后同一请求不再送达。
	t.Run("explicit session and permission revocation", func(t *testing.T) {
		registry.SetDefaults(map[string]string{"loop": "one"})
		// pluginID 标识从 Core 发起已注册平台动作的测试插件。
		const pluginID = "action-caller"
		if err := store.Component.AddInstall(ctx, component.Install{PluginID: pluginID, Role: component.RolePlugin, BuildDigest: []byte{1}}); err != nil {
			t.Fatal(err)
		}
		handler := mux.For(router.NewCaller(pluginID, "gen"))
		target := &pb.Target{AdapterInstanceId: "one", ChatId: "other:chat"}
		call := func(params string) wire.Response {
			t.Helper()
			request := &pb.ActionRequest{To: target, Name: "loop.echo", Version: 1, ParamsJson: params}
			encoded, err := proto.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			return handler(ctx, &wire.Inbound{Target: wire.ServiceAction, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: 1, Bytes: encoded}})
		}
		before := actionCount(t, "one")
		response := call(`{"value":"ok"}`)
		if response.Err != nil {
			t.Fatal(response.Err)
		}
		result := &pb.ActionResponse{}
		if response.Payload.SchemaID != validate.SchemaID(result) || response.Payload.SchemaVersion != 1 || response.Payload.Encoding != pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF {
			t.Fatalf("unexpected action result schema: %+v", response.Payload)
		}
		if err := proto.Unmarshal(response.Payload.Bytes, result); err != nil || result.ResultJson != ` {"value": "ok", "platform_extra": true} ` {
			t.Fatalf("result=%v error=%v", result, err)
		}
		assertActionDelta(t, "one", before, 1)
		if err := store.Component.SetAdapterInstanceAccess(ctx, pluginID, false, nil); err != nil {
			t.Fatal(err)
		}
		if response := call(`{"value":"ok"}`); response.Err.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
			t.Fatalf("revoked permission error=%v", response.Err)
		}
		assertActionDelta(t, "one", before, 1)
	})

	// 3. 验证绑定目标的权限范围与显式授权，与默认实例场景独立运行。
	t.Run("bound target", func(t *testing.T) {
		if err := process.StartInstance(ctx, "two", []byte(`{"account":"b"}`)); err != nil {
			t.Fatal(err)
		}
		registry.SetDefaults(map[string]string{"loop": "two"})
		// pluginID 标识必须沿用可信父调用目标的测试插件。
		const pluginID = "bound-caller"
		if err := store.Component.AddInstall(ctx, component.Install{PluginID: pluginID, Role: component.RolePlugin, BuildDigest: []byte{1}}); err != nil {
			t.Fatal(err)
		}
		if err := store.Component.SetAdapterInstanceAccess(ctx, pluginID, false, nil); err != nil {
			t.Fatal(err)
		}
		target := &pb.Target{AdapterId: "loop", AdapterInstanceId: "one", AccountId: "a", ChatId: "other:chat"}
		parent := &router.Invocation{PluginID: pluginID, DefaultTarget: target}
		handler := mux.For(router.NewCaller(pluginID, "gen"))
		call := func(name, instance string, automatic bool, to *pb.Target, parent *router.Invocation, version uint32, params string) wire.Response {
			t.Helper()
			request := &pb.ActionRequest{To: to, AdapterInstanceId: instance, Name: name, Version: version, ParamsJson: params, UseDefaultTarget: automatic}
			encoded, err := proto.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			return handler(ctx, &wire.Inbound{Target: wire.ServiceAction, ParentAttach: parent, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: 1, Bytes: encoded}})
		}
		beforeOne, beforeTwo := actionCount(t, "one"), actionCount(t, "two")
		var wantOne int
		for _, tc := range []struct {
			name, action, instance string
			automatic              bool
			to                     *pb.Target
			parent                 *router.Invocation
			version                uint32
			params                 string
			code                   pb.ErrorCode
		}{
			{"chat", "loop.echo", "one", true, nil, parent, 1, `{"value":"ok"}`, 0},
			{"account", "loop.account", "one", true, nil, parent, 1, `{"value":"ok"}`, 0},
			{"account event", "loop.account", "one", true, nil, &router.Invocation{PluginID: pluginID, Event: &pb.Event{AdapterInstanceId: proto.String("one")}}, 1, `{"value":"ok"}`, 0},
			{"other instance", "loop.echo", "two", true, nil, parent, 1, `{"value":"ok"}`, pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED},
			{"other chat", "loop.echo", "", false, &pb.Target{AdapterId: "loop", AdapterInstanceId: "one", ChatId: "other:other"}, parent, 1, `{"value":"ok"}`, pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED},
			{"old account", "loop.account", "one", false, nil, parent, 1, `{"value":"ok"}`, 0},
			{"explicit chat", "loop.echo", "", false, target, parent, 1, `{"value":"ok"}`, 0},
			{"hook", "loop.echo", "one", true, nil, &router.Invocation{PluginID: pluginID, DefaultTarget: target, SendForbidden: true}, 1, `{"value":"ok"}`, pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION},
		} {
			t.Run(tc.name, func(t *testing.T) {
				response := call(tc.action, tc.instance, tc.automatic, tc.to, tc.parent, tc.version, tc.params)
				if response.Err.GetCode() != tc.code {
					t.Fatalf("error=%v want=%v", response.Err, tc.code)
				}
				if tc.code == 0 {
					wantOne++
					result := &pb.ActionResponse{}
					if err := proto.Unmarshal(response.Payload.Bytes, result); err != nil || result.ResultJson != ` {"value": "ok", "platform_extra": true} ` {
						t.Fatalf("result=%v error=%v", result, err)
					}
				}
			})
		}
		if err := store.Component.SetAdapterInstanceAccess(ctx, pluginID, false, []string{"two"}); err != nil {
			t.Fatal(err)
		}
		if response := call("loop.echo", "two", true, nil, parent, 1, `{"value":"ok"}`); response.Err != nil {
			t.Fatal(response.Err)
		}
		assertActionDelta(t, "one", beforeOne, wantOne)
		assertActionDelta(t, "two", beforeTwo, 1)
	})

	// 4. 目录不能枚举未准入的账号和会话。停用再启动时即使平台、实例名、账号相同，
	// 旧目录的登记代次也不能提交动作；发现新代次后用实际平台调用计数验证执行。
	t.Run("discovery pins one live account", func(t *testing.T) {
		// pluginID 标识发起只读动作发现请求的测试插件。
		const pluginID = "discovery-caller"
		if err := store.Component.AddInstall(ctx, component.Install{PluginID: pluginID, Role: component.RolePlugin, BuildDigest: []byte{2}}); err != nil {
			t.Fatal(err)
		}
		if err := store.Component.SetAdapterInstanceAccess(ctx, pluginID, false, nil); err != nil {
			t.Fatal(err)
		}
		target := &pb.Target{AdapterId: "loop", AdapterInstanceId: "one", AccountId: "a", ChatId: "other:chat"}
		parent := &router.Invocation{PluginID: pluginID, DefaultTarget: target}
		handler := mux.For(router.NewCaller(pluginID, "gen"))
		call := func(service string, request proto.Message) wire.Response {
			t.Helper()
			raw, err := proto.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			return handler(ctx, &wire.Inbound{Target: service, ParentAttach: parent, Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(request), SchemaVersion: 1, Bytes: raw}})
		}
		discover := func(req *pb.AdapterDiscoverRequest) *pb.AdapterDiscoverResponse {
			t.Helper()
			reply := call(wire.ServiceAdapterDiscover, req)
			out := new(pb.AdapterDiscoverResponse)
			if reply.Err != nil || proto.Unmarshal(reply.Payload.Bytes, out) != nil || out.RegistryEpoch == 0 {
				t.Fatalf("discover %v: %v, %v", req, out, reply.Err)
			}
			return out
		}
		for _, req := range []*pb.AdapterDiscoverRequest{{AdapterInstanceId: "forbidden"}, {To: &pb.Target{AdapterInstanceId: "one", ChatId: "other:forbidden"}}} {
			if got := call(wire.ServiceAdapterDiscover, req).Err.GetCode(); got != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
				t.Fatalf("discover denied target %v: %v", req, got)
			}
		}
		current := discover(&pb.AdapterDiscoverRequest{})
		if !proto.Equal(current.Target, target) || len(current.Actions) != 2 || current.Messages == nil {
			t.Fatalf("wrong live catalog: %v", current)
		}
		for _, a := range current.Actions {
			spec := a.Declaration
			if a.Policy != pb.ToolPolicy_TOOL_POLICY_ALLOW || a.Support != pb.SupportStatus_SUPPORT_STATUS_SUPPORTED || a.Availability != pb.SupportStatus_SUPPORT_STATUS_UNSPECIFIED || spec.ParamsSchemaJson == "" || spec.ResultSchemaJson == "" || spec.Version != 1 {
				t.Fatalf("discovered action: %v", a)
			}
			if spec.Name == "loop.echo" && (spec.Description != "Echo a value" || spec.Effect != pb.ToolEffect_TOOL_EFFECT_READ_ONLY || spec.Scope != pb.ActionScope_ACTION_SCOPE_CHAT) {
				t.Fatalf("echo metadata: %v", spec)
			}
		}
		// 按账号发现仍列出会话动作的注册事实，但不把它标成当前可执行。
		account := discover(&pb.AdapterDiscoverRequest{AdapterInstanceId: "one"})
		for _, a := range account.Actions {
			if a.Declaration.Scope == pb.ActionScope_ACTION_SCOPE_CHAT && a.Availability != pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED {
				t.Fatalf("chat action without chat: %v", a)
			}
		}
		request := &pb.ActionRequest{To: target, ResolveScope: true, ExpectedAccount: "a", RegistryEpoch: current.RegistryEpoch, Name: "loop.account", Version: 1, ParamsJson: `{"value":"ok"}`}
		if result := call(wire.ServiceAction, request); result.Err != nil {
			t.Fatal(result.Err)
		}
		if err := process.StopInstance(ctx, "one"); err != nil {
			t.Fatal(err)
		}
		if err := process.StartInstance(ctx, "one", []byte(`{"account":"a"}`)); err != nil {
			t.Fatal(err)
		}
		fresh := discover(&pb.AdapterDiscoverRequest{To: target})
		if fresh.RegistryEpoch == current.RegistryEpoch {
			t.Fatal("reused stale registry epoch")
		}
		before := actionCount(t, "one")
		if result := call(wire.ServiceAction, request); result.Err.GetCode() != pb.ErrorCode_ERROR_CODE_UNAVAILABLE {
			t.Fatalf("stale execution: %v", result.Err)
		}
		assertActionDelta(t, "one", before, 0)
		request.RegistryEpoch = fresh.RegistryEpoch
		if result := call(wire.ServiceAction, request); result.Err != nil {
			t.Fatal(result.Err)
		}
		assertActionDelta(t, "one", before, 1)
	})
}
