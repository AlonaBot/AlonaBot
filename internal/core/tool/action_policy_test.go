package tool

import (
	"context"
	"testing"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	"github.com/AlonaBot/AlonaBot/contracts/i18n"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/policy"
	stateprofile "github.com/AlonaBot/AlonaBot/internal/core/state/profile"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

// activeAgentFixture 只为授权路径提供一个已连接身份；测试不把目录调用转给真实平台。
type activeAgentFixture struct {
	router.Plugin // 本测试只通过真实目录查找身份与激活状态，未派发任何回调。
	id            string
}

// PluginID 返回用来绑定可信 Adapter 调用身份的组件 ID。
func (p activeAgentFixture) PluginID() string { return p.id }

// Activated 报告该夹具连接在整个策略测试中保持在线。
func (p activeAgentFixture) Activated() bool { return true }

// Routes 返回空工具和命令路由，待测动作来自独立 Adapter 声明。
func (p activeAgentFixture) Routes() []*pb.RouteDescriptor { return nil }

// Messages 返回 nil，夹具不提供文案翻译。
func (p activeAgentFixture) Messages() *i18n.Catalog { return nil }

// DefaultLocale 返回夹具未设置的账号语言。
func (p activeAgentFixture) DefaultLocale() string { return "" }

// TestAdapterActionAuthorizationAcrossProfiles 用真实状态库验证目标 Profile 与版本隔离，
// 并在确认回调中撤权，证明一次确认不能带过最新策略。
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
	// agentID 标识只在回归测试内启用的 Agent，便于检查规则的调用者范围。
	const agentID = "alonabot-agent-fixture"
	// provider 标识测试动作所属的适配器组件，不随当前会话实例变化。
	const provider = "alonabot-adapter-loop"
	// action 固定测试声明与运行时目录共用的限定动作名。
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
	operation := adapterops.ActionOperation(action, 1)
	v1 := &pb.ActionDeclaration{Name: action, Version: 1, Effect: pb.ToolEffect_TOOL_EFFECT_DESTRUCTIVE}
	v2 := &pb.ActionDeclaration{Name: action, Version: 2, Effect: pb.ToolEffect_TOOL_EFFECT_UNSPECIFIED}

	// 1. 同一个 Action 的不同版本允许独立覆盖，目标会话的 Profile 优先于全局项。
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
	if safe != nil || list[v1] != pb.ToolPolicy_TOOL_POLICY_CONFIRM || list[v2] != pb.ToolPolicy_TOOL_POLICY_ALLOW {
		t.Fatalf("cross-target policies=%+v error=%v", list, safe)
	}
	if safe := catalog.AuthorizeAdapterAction(ctx, caller, in, source, action, 1, "{}"); safe.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("global deny error=%v", safe)
	}
	if safe := catalog.AuthorizeAdapterAction(ctx, caller, in, target, action, 2, "{}"); safe != nil {
		t.Fatalf("v2 should keep default allow: %v", safe)
	}

	// 2. 非交互请求无法确认；交互确认等待期间撤权，点击同意也不能放行动作。
	if safe := catalog.AuthorizeAdapterAction(ctx, caller, &wire.Inbound{}, target, action, 1, "{}"); safe.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("unattended action was not rejected: %v", safe)
	}
	catalog.confirmAction = func(_ context.Context, _ router.Caller, gotParent *router.Invocation, name, detail string, arguments bool) (bool, *pb.ErrorInfo) {
		if gotParent != parent || name != operation+" [test:group:restricted]" || detail != "{}" || !arguments {
			t.Errorf("confirmation used untrusted or wrong target: %q %q", name, detail)
		}
		override("deny")
		return true, nil
	}
	if safe := catalog.AuthorizeAdapterAction(ctx, caller, in, target, action, 1, "{}"); safe.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
		t.Fatalf("revoked action after confirmation was not denied: %v", safe)
	}

	// 3. 配置只影响 Agent，普通插件仍依靠原实例、会话和平台准入。
	if safe := catalog.AuthorizeAdapterAction(ctx, router.NewCaller("plugin", "mock"), in, target, action, 1, "{}"); safe != nil {
		t.Fatalf("agent policy leaked into plugin action: %v", safe)
	}
}
