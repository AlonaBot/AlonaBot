package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	toolapi "github.com/AlonaBot/AlonaBot/sdk/tool"
)

// note 是工具与同名服务共用的输入输出。
type note struct {
	Value string `json:"value"`
}

// noteResources 声明 note 的构建期 Schema。
func noteResources() componentresources.Resources {
	return componentresources.Resources{ServiceSchemas: map[string][]byte{
		schemaID[note](): []byte(`{"type":"object","properties":{"value":{"type":"string"}},"required":["value"]}`),
	}}
}

// toolProvider 登记访问范围、权限和缺省策略各不相同的工具。
func toolProvider(calls *journal) development.Component {
	p := sdk.NewPlugin()
	p.RPC(rpc.JSON[note, note]("provider/direct")).Access(rpc.AccessPublic).Handle(func(_ *sdk.RPCContext, in note) (note, error) {
		return note{Value: "rpc " + in.Value}, nil
	})
	for _, entry := range []struct {
		name       string
		access     toolapi.Access
		allowlist  []string
		permission permissionapi.Permission
		policy     toolapi.Default
	}{
		{name: "direct", access: toolapi.AccessPublic},
		{name: "listed", access: toolapi.AccessAllowlist, allowlist: []string{"caller"}},
		{name: "hidden", access: toolapi.AccessAllowlist, allowlist: []string{"another"}},
		{name: "guarded", access: toolapi.AccessPublic, permission: permissionapi.ChatAdmin},
		{name: "asked", access: toolapi.AccessPublic, policy: toolapi.DefaultConfirm},
	} {
		p.Tool(entry.name).Description("Echo the value").Access(entry.access, entry.allowlist...).
			Permission(entry.permission).DefaultPolicy(entry.policy).Handle(func(c *sdk.ToolContext, in note) (note, error) {
			calls.add(strings.Join([]string{entry.name, in.Value, c.Caller(), c.User(), c.Session()}, " "))
			if in.Value == "partial" {
				return note{Value: "kept"}, errcode.FailedPrecondition.New("tool stopped early")
			}
			return in, nil
		})
	}
	return native("provider", p, noteResources())
}

// toolCaller 以聊天命令发起工具、服务和操作确认；cancel 让测试结束一次在途调用。
func toolCaller(cancel <-chan struct{}) development.Component {
	p := sdk.NewPlugin()
	answer := func(value string, err error) (message.Content, error) {
		if err != nil {
			value = strings.TrimSpace(value + " " + errcode.Of(err).String())
		}
		return message.Text(value), nil
	}
	p.Command("invoke").Args("name", "value").Handle(func(c *sdk.CommandContext, name, value string) (message.Content, error) {
		ctx, stop := context.WithCancel(c)
		defer stop()
		go func() {
			select {
			case <-cancel:
				stop()
			case <-ctx.Done():
			}
		}()
		arguments, err := json.Marshal(note{Value: value})
		if err != nil {
			return nil, err
		}
		raw, err := toolapi.Invoke(ctx, "provider/"+name, arguments)
		var out note
		if len(raw) > 0 {
			if decodeErr := json.Unmarshal(raw, &out); decodeErr != nil {
				return nil, decodeErr
			}
		}
		return answer(out.Value, err)
	})
	p.Command("rpc").Args("name", "value").Handle(func(c *sdk.CommandContext, name, value string) (message.Content, error) {
		out, err := rpc.JSON[note, note]("provider/"+name).Call(c, note{Value: value})
		return answer(out.Value, err)
	})
	p.Command("tools").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		tools, err := toolapi.List(c)
		var names []string
		for _, entry := range tools {
			names = append(names, strings.TrimPrefix(entry.Name, "provider/")+"="+string(entry.Policy))
		}
		return answer(strings.Join(names, " "), err)
	})
	p.OnActivated(func(ctx context.Context) {
		// 同步失败时目录不会出现该操作，由策略用例报告。
		_ = toolapi.SyncOperations(ctx, []toolapi.OperationSpec{{Name: "mcp/files/write", DefaultPolicy: toolapi.DefaultConfirm, Effect: toolapi.Write}})
	})
	p.Command("operate").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		return answer("written", toolapi.Authorize(c, "mcp/files/write", "Write example.txt", toolapi.Write))
	})
	p.Command("operations").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		policies, err := toolapi.OperationPolicies(c)
		return answer(string(policies["mcp/files/write"]), err)
	})
	// 确认提示由 Core 直接发送，调用方的出站 Hook 不得改写。
	p.BeforeSend().ID("mark").Handle(func(_ *sdk.BeforeSendContext, _ string, chain message.Chain) (message.Chain, error) {
		return append(chain, message.Text("!")), nil
	})
	return native("caller", p, noteResources())
}

// TestToolAccess 验证工具与同名服务相互独立，并按访问名单、平台权限和父调用身份准入。
func TestToolAccess(t *testing.T) {
	var calls journal
	b := boot(t, setup{components: []development.Component{toolProvider(&calls), toolCaller(nil)}})
	b.expect("alice", "/tools", "asked=confirm direct=allow guarded=allow listed=allow!")
	for _, test := range []struct{ text, reply, call string }{
		{"/rpc direct one", "rpc one!", ""},
		{"/rpc listed one", "ERROR_CODE_NOT_FOUND!", ""},
		{"/invoke direct two", "two!", "direct two caller loop:alice " + loopSession},
		{"/invoke direct partial", "kept ERROR_CODE_FAILED_PRECONDITION!", "direct partial caller loop:alice " + loopSession},
		{"/invoke listed three", "three!", "listed three caller loop:alice " + loopSession},
		{"/invoke hidden four", "ERROR_CODE_NOT_FOUND!", ""},
		{"/invoke guarded five", "ERROR_CODE_PERMISSION_DENIED!", ""},
	} {
		b.expect("alice", test.text, test.reply)
		if got := strings.Join(calls.take(), ","); got != test.call {
			t.Fatalf("%s called %q, want %q", test.text, got, test.call)
		}
	}
	if got := replies(b.inject(incoming("alice", "/invoke guarded six", "loop.owner"))); !slices.Equal(got, []string{"six!"}) {
		t.Fatalf("owner reply = %q", got)
	}
}

// prompt 等待平台收到第 index 条消息，并返回其确认按钮的允许、拒绝令牌。
func (b *bot) prompt(index int, text string) (allow, deny string) {
	b.t.Helper()
	eventually(b.t, "confirmation prompt", func() bool { return len(b.platform.sends()) > index })
	record := b.platform.sends()[index]
	if !strings.HasPrefix(record.Chain.Text(), "Allow "+text) || record.Session != loopSession {
		b.t.Fatalf("confirmation prompt = %+v, want %q", record, text)
	}
	tokens := buttonTokens(b.t, record.Chain)
	if len(tokens) != 2 {
		b.t.Fatalf("confirmation tokens = %q", tokens)
	}
	return tokens[0], tokens[1]
}

// TestToolConfirmation 验证确认只接受发起者的一次决定，并在取消、重连后拒绝执行。
func TestToolConfirmation(t *testing.T) {
	var calls journal
	cancel := make(chan struct{})
	b := boot(t, setup{components: []development.Component{toolProvider(&calls), toolCaller(cancel)}})
	for _, test := range []struct {
		name, command, prompt string
		decide                func(allow, deny string)
		reply, edit           string
		executed              bool
	}{
		{"allow", "/invoke asked one", "provider/asked?", func(allow, _ string) { b.inject(click("alice", allow)) }, "one!", "Allowed: provider/asked", true},
		{"deny", "/invoke asked one", "provider/asked?", func(_, deny string) { b.inject(click("alice", deny)) }, "ERROR_CODE_PERMISSION_DENIED!", "Denied: provider/asked", false},
		{"another user cannot decide", "/invoke asked one", "provider/asked?", func(allow, deny string) {
			b.inject(click("bob", allow))
			b.inject(click("alice", deny))
		}, "ERROR_CODE_PERMISSION_DENIED!", "Denied: provider/asked", false},
		{"caller cancels", "/invoke asked one", "provider/asked?", func(string, string) { cancel <- struct{}{} }, "ERROR_CODE_CANCELLED!", "", false},
		{"provider reconnects", "/invoke asked one", "provider/asked?", func(allow, _ string) {
			if err := b.RestartDevelopment(t.Context(), "provider", nil); err != nil {
				t.Fatal(err)
			}
			b.inject(click("alice", allow))
		}, "ERROR_CODE_UNAVAILABLE!", "", false},
		{"dynamic operation", "/operate", "mcp/files/write?\nWrite example.txt", func(allow, _ string) { b.inject(click("alice", allow)) }, "written!", "Allowed: mcp/files/write", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			first := len(b.platform.sends())
			running := b.submit(incoming("alice", test.command))
			allow, deny := b.prompt(first, test.prompt)
			if got := calls.take(); len(got) != 0 {
				t.Fatalf("tool ran before confirmation: %v", got)
			}
			test.decide(allow, deny)
			receive(t, "confirmed command", running)

			// 决定后的令牌失效，重复点击不再执行。
			b.inject(click("alice", allow))
			b.inject(click("alice", deny))
			if got := calls.take(); len(got) != 0 != test.executed || len(got) > 1 {
				t.Errorf("executions = %v, want executed=%v", got, test.executed)
			}
			sends := b.platform.sends()[first:]
			if !slices.ContainsFunc(sends, func(record sent) bool { return record.Op == "send" && record.Chain.Text() == test.reply }) {
				t.Errorf("platform messages = %+v, want reply %q", sends, test.reply)
			}
			if test.edit != "" && !slices.ContainsFunc(sends, func(record sent) bool {
				return record.Op == "edit" && record.ID == sends[0].ID && record.Chain.Text() == test.edit
			}) {
				t.Errorf("platform messages = %+v, want prompt edited to %q", sends, test.edit)
			}
		})
	}
}

// TestToolConfirmationTimeout 验证无人决定的确认按期限结束，逾期点击不执行工具。
func TestToolConfirmationTimeout(t *testing.T) {
	var calls journal
	b := boot(t, setup{args: []string{"TOOL_CONFIRM_TIMEOUT=200ms"}, components: []development.Component{toolProvider(&calls), toolCaller(nil)}})
	running := b.submit(incoming("alice", "/invoke asked late"))
	allow, deny := b.prompt(0, "provider/asked?")
	receive(t, "expired confirmation", running)
	b.inject(click("alice", allow))
	b.inject(click("alice", deny))
	if texts := b.platform.texts(); !slices.Contains(texts, "ERROR_CODE_DEADLINE_EXCEEDED!") || calls.count("") != 0 {
		t.Fatalf("messages = %q executions = %v", texts, calls.take())
	}
}

// toolPolicyEntry 是工具策略目录的一行。
type toolPolicyEntry struct {
	PluginID   string   `json:"plugin_id"`
	Service    string   `json:"service"`
	Identities []string `json:"identities"`
	Default    string   `json:"default"`
	Override   string   `json:"override"`
}

// toolPolicy 等待目录列出指定工具或操作并返回该行。
func (b *bot) toolPolicy(plugin, service string) toolPolicyEntry {
	b.t.Helper()
	var found toolPolicyEntry
	eventually(b.t, "tool policy "+service, func() bool {
		entries := read[struct{ Policies []toolPolicyEntry }](b, "/api/v2/tools/policies").Policies
		index := slices.IndexFunc(entries, func(entry toolPolicyEntry) bool { return entry.PluginID == plugin && entry.Service == service })
		if index >= 0 {
			found = entries[index]
		}
		return index >= 0
	})
	return found
}

// TestToolPolicy 验证管理策略和配置文件覆盖立即作用于工具与组件上报的操作。
func TestToolPolicy(t *testing.T) {
	var calls journal
	b := boot(t, setup{components: []development.Component{toolProvider(&calls), toolCaller(nil)}})
	set := func(plugin, service, policy string) {
		t.Helper()
		b.admin(http.MethodPut, "/api/v2/tools/policies", map[string]any{"plugin_id": plugin, "service": service, "policy": policy}, http.StatusOK)
	}

	// 1. 全局策略改变目录和调用，恢复继承后回到组件声明。
	set("provider", "asked", "allow")
	b.expect("alice", "/invoke asked one", "one!")
	set("provider", "asked", "inherit")
	b.expect("alice", "/tools", "asked=confirm direct=allow guarded=allow listed=allow!")
	set("provider", "guarded", "confirm") // 没有权限的用户直接被拒，不发确认提示。
	calls.take()
	before := len(b.platform.sends())
	b.expect("alice", "/invoke guarded one", "ERROR_CODE_PERMISSION_DENIED!")
	if got := len(b.platform.sends()) - before; got != 1 || calls.count("") != 0 {
		t.Fatalf("denied user caused %d messages and executions %v", got, calls.take())
	}
	set("provider", "direct", "deny")
	b.expect("alice", "/invoke direct two", "ERROR_CODE_PERMISSION_DENIED!")
	b.expect("alice", "/tools", "asked=confirm guarded=confirm listed=allow!")
	if entry := b.toolPolicy("provider", "direct"); entry.Override != "deny" || entry.Default != "allow" || !slices.Equal(entry.Identities, []string{"tool"}) {
		t.Fatalf("tool policy = %+v", entry)
	}

	// 2. 会话配置文件优先于全局策略，其他会话不受影响。
	profile := createProfile(b, "tools")
	assignSession(b, loopSession, profile)
	b.admin(http.MethodPut, "/api/v2/profiles/"+profile+"/tools", map[string]any{"items": []map[string]string{{"tool": "provider/direct", "policy": "allow"}}}, http.StatusOK)
	b.expect("alice", "/invoke direct three", "three!")
	other := incoming("alice", "/invoke direct four")
	other.Session = "main:group:other"
	if got := replies(b.inject(other)); !slices.Equal(got, []string{"ERROR_CODE_PERMISSION_DENIED!"}) {
		t.Fatalf("other session replies = %q", got)
	}

	// 3. 组件上报的操作在首次执行前即可配置，组件读到同一结果。
	if entry := b.toolPolicy("caller", "mcp/files/write"); entry.Default != "confirm" || !slices.Equal(entry.Identities, []string{"operation"}) {
		t.Fatalf("operation policy = %+v", entry)
	}
	b.expect("alice", "/operations", "confirm!")
	set("caller", "mcp/files/write", "deny")
	b.expect("alice", "/operations", "deny!")
	b.expect("alice", "/operate", "written ERROR_CODE_PERMISSION_DENIED!")
}
