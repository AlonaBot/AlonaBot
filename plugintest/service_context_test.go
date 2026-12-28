package plugintest

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	callerpermission "github.com/AlonaBot/AlonaBot/sdk/permission/caller"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

type serviceContextInfo struct {
	ChatType message.ChatType `json:"chat_type"`
	User     string           `json:"user"`
	Session  string           `json:"session"`
}

// TestServiceInvocationContext 验证并行 Harness 各自使用本次绑定处理群聊命令与 JSON Service。
func TestServiceInvocationContext(t *testing.T) {
	for _, reply := range []string{"first session reset", "second session reset"} {
		t.Run(reply, func(t *testing.T) {
			t.Parallel()
			verifyServiceInvocationContext(t, reply)
		})
	}
}

// verifyServiceInvocationContext 核对真实 RPC 透传会话身份，并读取本套件的配置资源。
func verifyServiceInvocationContext(t *testing.T, reply string) {
	t.Helper()
	caller, provider := sdk.NewPlugin(), sdk.NewPlugin()
	typ := reflect.TypeFor[serviceContextInfo]()
	bindings := make(map[*sdk.Plugin]componentresources.Binding)
	for p, id := range map[*sdk.Plugin]string{caller: "context-caller", provider: "context-provider"} {
		bindings[p] = componentresources.Binding{Resources: componentresources.Resources{
			Manifest: []byte(fmt.Sprintf("id: %s\nname: %s\nversion: 0.1.0\nauthor: AlonaBot\nrole: plugin\nsource: github.com/AlonaBot/AlonaBot\n", id, id)),
			ServiceSchemas: map[string][]byte{
				typ.PkgPath() + "." + typ.Name(): []byte(`{"type":"object","properties":{"chat_type":{"type":"integer"},"user":{"type":"string"},"session":{"type":"string"}},"required":["chat_type","user","session"]}`),
			},
		}}
	}
	binding := bindings[caller]
	binding.Resources.ConfigSchema = []byte(fmt.Sprintf(`{"reply":{"type":"string","options":[%q],"required":true}}`, reply))
	bindings[caller] = binding
	declaration := rpc.JSON[serviceContextInfo, serviceContextInfo]("context-provider/conversation.reset")
	provider.RPC(declaration).Permission(callerpermission.Any).Handle(func(c *sdk.RPCContext, _ serviceContextInfo) (serviceContextInfo, error) {
		return serviceContextInfo{ChatType: c.ChatType(), User: c.User(), Session: c.Session()}, nil
	})
	caller.Command("new").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		got, err := declaration.Call(c, serviceContextInfo{})
		if err != nil {
			return nil, err
		}
		want := serviceContextInfo{ChatType: c.ChatType(), User: c.User(), Session: c.Session()}
		if got != want || got.ChatType != message.ChatGroup {
			return nil, fmt.Errorf("service context = %+v, want %+v with group chat type", got, want)
		}
		return message.Text(c.Config().String("reply")), nil
	})
	test := New(t).Plugin(caller).Plugin(provider).Config(caller, fmt.Sprintf(`{"reply":%q}`, reply))
	test.bindings = bindings
	h := test.Start()
	h.Text(Group("room"), User{ID: "alice"}, "/new").RequireReply(t, reply)
}
