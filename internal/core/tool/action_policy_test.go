package tool

import (
	"context"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/buttons"
	"github.com/AlonaBot/AlonaBot/internal/core/permission"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/policy"
	stateprofile "github.com/AlonaBot/AlonaBot/internal/core/state/profile"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"google.golang.org/protobuf/proto"
)

// activeAgentFixture 只为授权路径提供一个已连接身份；测试不把目录调用转给真实平台。
type activeAgentFixture struct {
	router.Plugin // 本测试只通过真实目录查找身份与激活状态，未派发任何回调。
	id            string
	routes        []*pb.RouteDescriptor
}

// PluginID 返回用来绑定可信 Adapter 调用身份的组件 ID。
func (p activeAgentFixture) PluginID() string { return p.id }

// Activated 报告该夹具连接在整个策略测试中保持在线。
func (p activeAgentFixture) Activated() bool { return true }

// Routes 返回夹具声明的工具和命令路由。
func (p activeAgentFixture) Routes() []*pb.RouteDescriptor { return p.routes }

// Messages 返回 nil，夹具不提供文案翻译。
func (p activeAgentFixture) Messages() *i18n.Catalog { return nil }

// DefaultLocale 返回夹具未设置的账号语言。
func (p activeAgentFixture) DefaultLocale() string { return "" }

// TestAdapterActionAuthorizationAcrossProfiles 验证同名动作各版本共用策略，目标 Profile 可覆盖全局策略。
// 测试在等待确认时改为拒绝，用户点击同意也不能执行。
func TestAdapterActionAuthorizationAcrossProfiles(t *testing.T) {
	ctx := t.Context()
	store, err := state.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	// agentID 是测试中模拟的 Agent 组件 ID。
	const agentID = "alonabot-agent-fixture"
	// provider 是测试动作所属的 Adapter 组件 ID。
	const provider = "alonabot-adapter-loop"
	// action 是此测试使用的限定动作名。
	const action = "loop.mute"
	if err := store.Component.AddInstall(ctx, component.Install{PluginID: provider, Role: component.RoleAdapter, AdapterID: "loop", BuildDigest: []byte{}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Profile.Create(ctx, stateprofile.Profile{ID: "restricted", Name: "Restricted"}, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := store.Profile.Assign(ctx, "test", "test:group:restricted", "restricted"); err != nil {
		t.Fatal(err)
	}
	routes := router.New(router.Options{})
	caller := router.NewCaller(agentID, "fixtures")
	routes.Attach(activeAgentFixture{id: agentID}, caller)
	catalog := New(store, routes, profile.Reader{Store: store}, func(context.Context) (string, error) { return agentID, nil })
	source := &pb.Target{AdapterId: "loop", AdapterInstanceId: "test", ChatId: "group:source"}
	target := &pb.Target{AdapterId: "loop", AdapterInstanceId: "test", ChatId: "group:restricted"}
	parent := &router.Invocation{PluginID: agentID, ProfileID: profile.Default, DefaultTarget: source}
	in := &wire.Inbound{ParentCallID: 1, ParentAttach: parent}
	operation := adapterops.ActionOperation(action)
	v1 := &pb.ActionDeclaration{Name: action, Version: 1, Effect: pb.ToolEffect_TOOL_EFFECT_DESTRUCTIVE}
	v2 := &pb.ActionDeclaration{Name: action, Version: 2, Effect: pb.ToolEffect_TOOL_EFFECT_UNSPECIFIED}

	// 1. 先建立不同目标的策略，确认执行使用的是目标会话的设置，不是触发调用的会话。
	global := func(value pb.ToolPolicy) {
		t.Helper()
		if err := catalog.SetPolicy(ctx, policy.Tool{PluginID: provider, Service: operation, Policy: value}); err != nil {
			t.Fatal(err)
		}
	}
	override := func(value string) {
		t.Helper()
		if err := store.Profile.PutTools(ctx, []stateprofile.Tool{{ProfileID: "restricted", PluginID: provider, Name: operation, Operation: true, Policy: value}}); err != nil {
			t.Fatal(err)
		}
	}
	global(pb.ToolPolicy_TOOL_POLICY_DENY)
	override("confirm")
	list, safe := catalog.AdapterActionPolicies(ctx, caller, in, target, []*pb.ActionDeclaration{v1, v2})
	if safe != nil || list[v1] != pb.ToolPolicy_TOOL_POLICY_CONFIRM || list[v2] != pb.ToolPolicy_TOOL_POLICY_CONFIRM {
		t.Fatalf("cross-target policies=%+v error=%v", list, safe)
	}
	if safe := catalog.AuthorizeAdapterAction(ctx, caller, in, source, v1, "{}", ""); safe.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("global deny error=%v", safe)
	}

	// 2. 再测试两条不能执行的路线：没有用户可确认，以及等待时管理员收回权限。
	if safe := catalog.AuthorizeAdapterAction(ctx, caller, &wire.Inbound{}, target, v1, "{}", ""); safe.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("unattended action was not rejected: %v", safe)
	}
	catalog.confirmAction = func(_ context.Context, _ router.Caller, gotParent *router.Invocation, name, detail string, arguments bool, _ string) (bool, *pb.ErrorInfo) {
		if gotParent != parent || name != operation+" [test:group:restricted]" || detail != "{}" || !arguments {
			t.Errorf("confirmation used untrusted or wrong target: %q %q", name, detail)
		}
		override("deny")
		return true, nil
	}
	if safe := catalog.AuthorizeAdapterAction(ctx, caller, in, target, v1, "{}", ""); safe.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("revoked action after confirmation was not denied: %v", safe)
	}

	// 3. 最后用普通插件重复调用，确认 Agent 的策略没有扩展到普通插件。
	if safe := catalog.AuthorizeAdapterAction(ctx, router.NewCaller("plugin", "mock"), in, target, v1, "{}", ""); safe != nil {
		t.Fatalf("agent policy leaked into plugin action: %v", safe)
	}
}

// TestToolUserPermissionRestrictions 验证工具、托管操作与平台动作在发现与执行两端的全局用户权限收紧及后台拒绝语义。
func TestToolUserPermissionRestrictions(t *testing.T) {
	ctx := t.Context()
	store, err := state.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	const (
		agentID  = "alonabot-agent-fixture"
		pluginID = "demo"
		adapter  = "alonabot-adapter-loop"
		action   = "loop.mute"
	)
	for _, install := range []component.Install{
		{PluginID: agentID, Role: component.RoleAgent, BuildDigest: []byte{}},
		{PluginID: pluginID, Role: component.RolePlugin, BuildDigest: []byte{}},
		{PluginID: adapter, Role: component.RoleAdapter, AdapterID: "loop", BuildDigest: []byte{}},
	} {
		if err := store.Component.AddInstall(ctx, install); err != nil {
			t.Fatal(err)
		}
	}

	routes := router.New(router.Options{})
	agentCaller := router.NewCaller(agentID, "g-agent")
	routes.Attach(activeAgentFixture{id: agentID}, agentCaller)
	routes.Attach(activeAgentFixture{id: pluginID, routes: []*pb.RouteDescriptor{{
		RouteId:    validate.ToolRoutePrefix + "echo",
		Kind:       pb.RouteKind_ROUTE_KIND_TOOL,
		Permission: &pb.Permission{Node: &pb.Permission_Caller{Caller: &pb.CallerPermission{Match: &pb.CallerPermission_Any{Any: true}}}},
		Spec: &pb.RouteDescriptor_Tool{Tool: &pb.ToolSpec{
			Name:            "echo",
			DefaultPolicy:   pb.ToolPolicy_TOOL_POLICY_ALLOW,
			Effect:          pb.ToolEffect_TOOL_EFFECT_READ_ONLY,
			InputSchemaJson: `{"type":"object"}`,
		}},
	}}}, router.NewCaller(pluginID, "g-demo"))

	catalog := New(store, routes, profile.Reader{Store: store}, func(context.Context) (string, error) { return agentID, nil })
	mux := router.NewMux()
	catalog.Register(mux)
	dispatched := false
	catalog.RegisterInvoke(mux, InvokeOptions{
		Buttons: buttons.New(store.Button, time.Now, time.Minute, nil),
		Dispatch: func(_ context.Context, _, _ router.Caller, _ *wire.Inbound, _ *pb.RouteDescriptor, _ []byte) (wire.Response, []*pb.SendResult, bool) {
			dispatched = true
			return wire.Response{Payload: wire.Payload{Bytes: []byte(`{"ok":true}`)}}, nil, false
		},
	})

	operation := adapterops.ActionOperation(action)
	if err := catalog.SetPolicy(ctx,
		policy.Tool{PluginID: pluginID, Service: "echo", Permissions: []string{"onebot11.group_owner"}},
		policy.Tool{PluginID: agentID, Service: "mcp/fs/write", Permissions: []string{"admin"}},
		policy.Tool{PluginID: adapter, Service: operation, Policy: pb.ToolPolicy_TOOL_POLICY_ALLOW, Permissions: []string{"admin", "onebot11.group_owner"}},
	); err != nil {
		t.Fatal(err)
	}

	source := &pb.Target{AdapterId: "loop", AdapterInstanceId: "test", ChatId: "group:1"}
	inboundFor := func(targetService string, msg proto.Message, perms []string) *wire.Inbound {
		t.Helper()
		raw, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		in := &wire.Inbound{
			Target:  targetService,
			Payload: wire.Payload{Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_PROTOBUF, SchemaID: validate.SchemaID(msg), SchemaVersion: 1, Bytes: raw},
		}
		if perms != nil {
			in.ParentCallID = 1
			in.ParentAttach = &router.Invocation{
				PluginID:      agentID,
				ProfileID:     profile.Default,
				DefaultTarget: source,
				Event:         &pb.Event{Actor: &pb.Actor{ExternalUserId: "u1", Permissions: perms}},
			}
		}
		return in
	}

	// 1. 插件 Tool：普通用户与无 Actor 后台调用均在发现与执行两阶段被隐藏/拒绝；群主可通过。
	listTools := func(perms []string) int {
		t.Helper()
		resp := mux.For(agentCaller)(ctx, inboundFor(wire.ServiceToolList, &pb.ToolListRequest{}, perms))
		if resp.Err != nil {
			t.Fatalf("tool.list err=%v", resp.Err)
		}
		var out pb.ToolListResponse
		if err := proto.Unmarshal(resp.Payload.Bytes, &out); err != nil {
			t.Fatal(err)
		}
		return len(out.GetTools())
	}
	if got := listTools(nil); got != 0 {
		t.Fatalf("background list exposed restricted tool: %d", got)
	}
	if got := listTools([]string{"user"}); got != 0 {
		t.Fatalf("plain user list exposed restricted tool: %d", got)
	}
	if got := listTools([]string{"user", "onebot11.group_owner"}); got != 1 {
		t.Fatalf("group owner should see restricted tool: %d", got)
	}

	invokeReq := &pb.ToolInvokeRequest{Name: pluginID + "/echo", ArgumentsJson: "{}"}
	if resp := mux.For(agentCaller)(ctx, inboundFor(wire.ServiceToolInvoke, invokeReq, []string{"user"})); resp.Err.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("plain user invoke not denied: %v", resp.Err)
	}
	if resp := mux.For(agentCaller)(ctx, inboundFor(wire.ServiceToolInvoke, invokeReq, []string{"onebot11.group_owner"})); resp.Err != nil || !dispatched {
		t.Fatalf("group owner invoke failed: err=%v dispatched=%v", resp.Err, dispatched)
	}

	// 2. 托管操作：非管理员在 operationPolicies 中收到 DENY 且 confirm 拒绝；管理员允许。
	opPolicies := func(perms []string) pb.ToolPolicy {
		t.Helper()
		resp := mux.For(agentCaller)(ctx, inboundFor(wire.ServiceToolOperationPolicies, &pb.ToolOperationPoliciesRequest{}, perms))
		if resp.Err != nil {
			t.Fatalf("operationPolicies err=%v", resp.Err)
		}
		var out pb.ToolOperationPoliciesResponse
		if err := proto.Unmarshal(resp.Payload.Bytes, &out); err != nil {
			t.Fatal(err)
		}
		for _, item := range out.GetPolicies() {
			if item.GetName() == "mcp/fs/write" {
				return item.GetPolicy()
			}
		}
		return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED
	}
	if got := opPolicies(nil); got != pb.ToolPolicy_TOOL_POLICY_DENY {
		t.Fatalf("background operation policy = %v, want DENY", got)
	}
	if got := opPolicies([]string{"user"}); got != pb.ToolPolicy_TOOL_POLICY_DENY {
		t.Fatalf("plain user operation policy = %v, want DENY", got)
	}
	if got := opPolicies([]string{"admin"}); got != pb.ToolPolicy_TOOL_POLICY_ALLOW {
		t.Fatalf("admin operation policy = %v, want ALLOW", got)
	}
	confirmReq := &pb.ToolConfirmRequest{Operation: "mcp/fs/write", Effect: pb.ToolEffect_TOOL_EFFECT_DESTRUCTIVE}
	if resp := mux.For(agentCaller)(ctx, inboundFor(wire.ServiceToolConfirm, confirmReq, []string{"user"})); resp.Err.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("plain user confirm not denied: %v", resp.Err)
	}
	if resp := mux.For(agentCaller)(ctx, inboundFor(wire.ServiceToolConfirm, confirmReq, []string{"admin"})); resp.Err != nil {
		t.Fatalf("admin confirm failed: %v", resp.Err)
	}

	// 3. 平台动作：普通用户与无 Actor 后台调用被发现与执行拒绝；群主或管理员放行。
	decl := &pb.ActionDeclaration{Name: action, Version: 1, Effect: pb.ToolEffect_TOOL_EFFECT_DESTRUCTIVE}
	inUser := &wire.Inbound{ParentCallID: 1, ParentAttach: &router.Invocation{PluginID: agentID, ProfileID: profile.Default, DefaultTarget: source, Event: &pb.Event{Target: source, Actor: &pb.Actor{ExternalUserId: "u1", Permissions: []string{"user"}}}}}
	inOwner := &wire.Inbound{ParentCallID: 1, ParentAttach: &router.Invocation{PluginID: agentID, ProfileID: profile.Default, DefaultTarget: source, Event: &pb.Event{Target: source, Actor: &pb.Actor{ExternalUserId: "u2", Permissions: []string{"onebot11.group_owner"}}}}}
	if list, safe := catalog.AdapterActionPolicies(ctx, agentCaller, inUser, source, []*pb.ActionDeclaration{decl}); safe != nil || list[decl] != pb.ToolPolicy_TOOL_POLICY_DENY {
		t.Fatalf("plain user action discovery = %v err=%v", list, safe)
	}
	if list, safe := catalog.AdapterActionPolicies(ctx, agentCaller, &wire.Inbound{}, source, []*pb.ActionDeclaration{decl}); safe != nil || list[decl] != pb.ToolPolicy_TOOL_POLICY_DENY {
		t.Fatalf("background action discovery = %v err=%v", list, safe)
	}
	if list, safe := catalog.AdapterActionPolicies(ctx, agentCaller, inOwner, source, []*pb.ActionDeclaration{decl}); safe != nil || list[decl] != pb.ToolPolicy_TOOL_POLICY_ALLOW {
		t.Fatalf("owner action discovery = %v err=%v", list, safe)
	}
	if safe := catalog.AuthorizeAdapterAction(ctx, agentCaller, inUser, source, decl, "{}", ""); safe.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("plain user action execute not denied: %v", safe)
	}
	if safe := catalog.AuthorizeAdapterAction(ctx, agentCaller, &wire.Inbound{}, source, decl, "{}", ""); safe.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("background action execute not denied: %v", safe)
	}
	if safe := catalog.AuthorizeAdapterAction(ctx, agentCaller, inOwner, source, decl, "{}", ""); safe != nil {
		t.Fatalf("owner action execute failed: %v", safe)
	}
}

// TestDeclaredActionPermissions 验证平台动作的默认策略与声明权限在发现和执行两端一致，
// 且来源会话的群管理员身份不能用于其他会话或账号动作。
func TestDeclaredActionPermissions(t *testing.T) {
	ctx := t.Context()
	store, err := state.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	const (
		agentID = "alonabot-agent-fixture"
		adapter = "alonabot-adapter-loop"
		action  = "loop.mute"
	)
	if err := store.Component.AddInstall(ctx, component.Install{PluginID: adapter, Role: component.RoleAdapter, AdapterID: "loop", BuildDigest: []byte{}}); err != nil {
		t.Fatal(err)
	}
	routes := router.New(router.Options{})
	agent := router.NewCaller(agentID, "fixtures")
	routes.Attach(activeAgentFixture{id: agentID}, agent)
	catalog := New(store, routes, profile.Reader{Store: store}, func(context.Context) (string, error) { return agentID, nil })

	source := &pb.Target{AdapterId: "loop", AdapterInstanceId: "test", ChatId: "group:source"}
	other := &pb.Target{AdapterId: "loop", AdapterInstanceId: "test", ChatId: "group:other"}
	account := &pb.Target{AdapterId: "loop", AdapterInstanceId: "test"}
	from := func(permissions ...string) *wire.Inbound {
		return &wire.Inbound{ParentCallID: 1, ParentAttach: &router.Invocation{PluginID: agentID, ProfileID: profile.Default, DefaultTarget: source,
			Event: &pb.Event{Target: source, Actor: &pb.Actor{ExternalUserId: "u1", Permissions: permissions}}}}
	}
	check := func(name string, caller router.Caller, in *wire.Inbound, target *pb.Target, declaration *pb.ActionDeclaration, allowed bool) {
		t.Helper()
		if caller == agent {
			policies, safe := catalog.AdapterActionPolicies(ctx, caller, in, target, []*pb.ActionDeclaration{declaration})
			if got := policies[declaration] == pb.ToolPolicy_TOOL_POLICY_ALLOW; safe != nil || got != allowed {
				t.Errorf("%s: discovery allowed=%v want=%v error=%v", name, got, allowed, safe)
			}
		}
		if safe := catalog.AuthorizeAdapterAction(ctx, caller, in, target, declaration, "{}", ""); (safe == nil) != allowed {
			t.Errorf("%s: execution error=%v want allowed=%v", name, safe, allowed)
		}
	}

	// 1. 没有覆盖时只有只读动作可用；普通插件不受影响。
	for effect, allowed := range map[pb.ToolEffect]bool{
		pb.ToolEffect_TOOL_EFFECT_UNSPECIFIED: false,
		pb.ToolEffect_TOOL_EFFECT_READ_ONLY:   true,
		pb.ToolEffect_TOOL_EFFECT_WRITE:       false,
		pb.ToolEffect_TOOL_EFFECT_DESTRUCTIVE: false,
	} {
		declaration := &pb.ActionDeclaration{Name: action, Version: 1, Effect: effect}
		check(effect.String(), agent, from("admin", "user"), source, declaration, allowed)
		check("plugin "+effect.String(), router.NewCaller("plugin", "mock"), from("user"), source, declaration, true)
	}

	// 2. 启用后仍须满足声明的权限。
	if err := catalog.SetPolicy(ctx, policy.Tool{PluginID: adapter, Service: adapterops.ActionOperation(action), Policy: pb.ToolPolicy_TOOL_POLICY_ALLOW}); err != nil {
		t.Fatal(err)
	}
	mute := &pb.ActionDeclaration{Name: action, Version: 1, Effect: pb.ToolEffect_TOOL_EFFECT_WRITE, Permission: permission.Override([]string{"chat_admin", "admin"})}
	check("member", agent, from("user"), source, mute, false)
	check("background", agent, &wire.Inbound{}, source, mute, false)
	check("chat admin", agent, from("chat_admin", "user"), source, mute, true)
	check("chat admin in another chat", agent, from("chat_admin", "user"), other, mute, false)
	check("chat admin on the account", agent, from("chat_admin", "user"), account, mute, false)
	check("core admin in another chat", agent, from("admin", "user"), other, mute, true)

	// 3. 在途聊天事件硬锁定到来源实例：即使持有管理员权限也不能跨平台或跨账号发现/调用动作。
	if err := store.Component.AddInstall(ctx, component.Install{PluginID: "alonabot-adapter-tg", Role: component.RoleAdapter, AdapterID: "telegram", BuildDigest: []byte{}}); err != nil {
		t.Fatal(err)
	}
	tgRead := &pb.ActionDeclaration{Name: "telegram.get_chat", Version: 1, Scope: pb.ActionScope_ACTION_SCOPE_CHAT, Effect: pb.ToolEffect_TOOL_EFFECT_READ_ONLY}
	tgTarget := &pb.Target{AdapterId: "telegram", AdapterInstanceId: "tg-main", ChatId: "group:tg1"}
	samePlatformOtherAccount := &pb.Target{AdapterId: "loop", AdapterInstanceId: "test-2", ChatId: "group:other"}
	check("cross-platform in-flight denied", agent, from("admin", "user"), tgTarget, tgRead, false)
	check("cross-account same-platform in-flight denied", agent, from("admin", "user"), samePlatformOtherAccount, &pb.ActionDeclaration{Name: action, Version: 1, Effect: pb.ToolEffect_TOOL_EFFECT_READ_ONLY}, false)
	// 无父事件（如定时任务显式目标）仍可正常访问该目标所属实例的动作。
	check("scheduled task explicit target allowed", agent, &wire.Inbound{}, tgTarget, tgRead, true)

	// 4. 会话类型隔离：声明 allowed_chat_types 的动作仅在匹配的聊天类型中可见与可执行；未声明时保持兼容。
	groupOnly := &pb.ActionDeclaration{
		Name: action, Version: 1, Scope: pb.ActionScope_ACTION_SCOPE_CHAT,
		Effect: pb.ToolEffect_TOOL_EFFECT_READ_ONLY, AllowedChatTypes: []pb.ChatType{pb.ChatType_CHAT_TYPE_GROUP},
	}
	privateChat := &pb.Target{AdapterId: "loop", AdapterInstanceId: "test", ChatId: "private:u1"}
	fromPrivate := &wire.Inbound{ParentCallID: 1, ParentAttach: &router.Invocation{PluginID: agentID, ProfileID: profile.Default, DefaultTarget: privateChat,
		Event: &pb.Event{Target: privateChat, Actor: &pb.Actor{ExternalUserId: "u1", Permissions: []string{"admin", "user"}}}}}
	check("group-only in private denied", agent, fromPrivate, privateChat, groupOnly, false)
	check("group-only in group allowed", agent, from("admin", "user"), source, groupOnly, true)
	legacyRead := &pb.ActionDeclaration{Name: action, Version: 1, Scope: pb.ActionScope_ACTION_SCOPE_CHAT, Effect: pb.ToolEffect_TOOL_EFFECT_READ_ONLY}
	check("legacy unrestricted in private allowed", agent, fromPrivate, privateChat, legacyRead, true)
}
