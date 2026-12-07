package integration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk"
	buttonapi "github.com/AlonaBot/AlonaBot/sdk/button"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	eventapi "github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
	ruleapi "github.com/AlonaBot/AlonaBot/sdk/rule"
	sendapi "github.com/AlonaBot/AlonaBot/sdk/send"
)

// TestEventRouting 验证事件改写、匹配规则、优先级和停止传播的组合结果。
func TestEventRouting(t *testing.T) {
	var calls journal
	plugin := func(id string, priority int32) development.Component {
		p := sdk.NewPlugin()
		// 逆序登记，确认同优先级按 route_id 排序。
		for _, route := range []string{"z", "a"} {
			p.On(eventapi.MessageCreated).ID(route).Priority(priority).Handle(func(*sdk.EventContext) error {
				calls.add(id + "/" + route)
				return nil
			})
		}
		return native(id, p, componentresources.Resources{})
	}
	rules := sdk.NewPlugin()
	rules.PreEvent(eventapi.MessageCreated).ID("rewrite").Handle(func(c *sdk.PreEventContext, payload *message.CreatedPayload) (*message.CreatedPayload, error) {
		if payload.Chain.Text() == "rewrite" {
			payload.Chain = message.Chain{message.Text("/echo rewritten")}
		}
		ev := c.Event() // 可信身份只读，改动不得传给后续 Handler。
		ev.Actor.ExternalUserID, ev.Actor.Permissions, ev.Session = "mallory", []string{"admin"}, "loop:foreign"
		return payload, nil
	})
	rules.Command("echo").Args("value").Handle(func(c *sdk.CommandContext, value string) (message.Content, error) {
		actor := c.Event().Actor
		if actor.ExternalUserID != "alice" || slices.Contains(actor.Permissions, "admin") || c.Session() != loopSession {
			return nil, errors.New("PreEvent changed the trusted identity")
		}
		return message.Text(value), nil
	})
	rules.Command("rejected").Rule(func(*sdk.RuleContext) (bool, error) { return false, nil }).Handle(func(*sdk.CommandContext) error {
		calls.add("rejected")
		return nil
	})
	rules.Keyword("broken").Rule(func(*sdk.RuleContext) (bool, error) { return false, errors.New("rule failed") }).Handle(func(*sdk.MessageContext) error {
		calls.add("broken")
		return nil
	})
	rules.Command("stop").Handle(func(c *sdk.CommandContext) error { c.StopPropagation(); return nil })
	rules.Raw().Handle(func(c *sdk.MessageContext) error { calls.add("raw:" + c.Text()); return nil })

	b := boot(t, setup{components: []development.Component{plugin("beta", 0), plugin("alpha", 0), plugin("early", -1), native("rules", rules, componentresources.Resources{})}})
	everyone := []string{"early/a", "early/z", "alpha/a", "alpha/z", "beta/a", "beta/z"}
	for _, test := range []struct {
		text, reply string
		want        []string
	}{
		{"hello", "", append([]string{"raw:hello"}, everyone...)},
		{"rewrite", "rewritten", everyone},
		{"/rejected", "", everyone},
		{"broken", "", append([]string{"raw:broken"}, everyone...)},
		{"/stop", "", nil},
	} {
		t.Run(test.text, func(t *testing.T) {
			got := replies(b.say("alice", test.text))
			if test.reply == "" && len(got) != 0 || test.reply != "" && !slices.Equal(got, []string{test.reply}) {
				t.Errorf("replies = %q, want %q", got, test.reply)
			}
			if got := calls.take(); !slices.Equal(got, test.want) {
				t.Errorf("calls = %v, want %v", got, test.want)
			}
		})
	}
}

// TestSendHooks 验证发送前改写与拒绝，以及平台回执不等待发送后观察。
func TestSendHooks(t *testing.T) {
	var observed journal
	release := make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	banned := make(chan error, 8)
	p := sdk.NewPlugin()
	p.BeforeSend().ID("before").Handle(func(_ *sdk.BeforeSendContext, _ string, chain message.Chain) (message.Chain, error) {
		if chain.Text() == "forbidden" {
			return nil, errcode.PermissionDenied.New("send rejected by hook")
		}
		return message.Chain{message.Text("checked " + chain.Text())}, nil
	})
	for _, id := range []string{"b", "a"} {
		p.AfterSend().ID(id).Handle(func(c *sdk.AfterSendContext, _ string, result *message.SendResult, err error) error {
			if id == "a" {
				<-release
				_, sendErr := rpc.Proto[*pb.SendRequest, *pb.SendResult](wire.ServiceSend).Call(c, &pb.SendRequest{})
				banned <- sendErr
			}
			if err != nil {
				observed.add(fmt.Sprintf("%s %v", id, errcode.Of(err)))
				return nil
			}
			observed.add(fmt.Sprintf("%s %s editing=%q", id, result.PrimaryPlatformMessageID, c.Editing()))
			return errors.New("observer diagnostics do not affect the send")
		})
	}
	p.Command("publish").Handle(func(c *sdk.CommandContext) (message.Content, error) {
		result, err := c.Send(message.Text("draft"))
		if err != nil {
			return nil, err
		}
		if _, err := c.Edit(result.Ref(), message.Text("final")); err != nil {
			return nil, err
		}
		return message.Text("automatic"), nil
	})
	p.Command("reject").Handle(func(c *sdk.CommandContext) error {
		if _, err := c.Send(message.Text("forbidden")); errcode.Of(err) != errcode.PermissionDenied {
			return fmt.Errorf("rejected send error: %v", err)
		}
		return nil
	})
	b := boot(t, setup{components: []development.Component{native("hooks", p, componentresources.Resources{})}})
	t.Cleanup(resume) // 断言失败时先放行观察回调，再停止 Core。

	// 1. 观察回调仍阻塞时，显式发送、编辑和自动回复均已取得平台回执。
	b.expect("alice", "/publish", "checked draft", "checked final", "checked automatic")
	var operations []string
	for _, record := range b.platform.sends() {
		operations = append(operations, record.Op+record.ID)
	}
	if want := []string{"send1", "edit1", "send3"}; !slices.Equal(operations, want) {
		t.Fatalf("platform operations = %v, want %v", operations, want)
	}
	if got := observed.take(); len(got) != 0 {
		t.Fatalf("blocked observers finished early: %v", got)
	}

	// 2. 放行后每次发送只观察一次，且观察回调不能再次发送。
	resume()
	eventually(t, "send observers", func() bool { return observed.count("") == 6 })
	got := observed.take()
	for _, result := range []string{`1 editing=""`, `1 editing="loop:group#topic/1@main"`, `3 editing=""`} {
		first, second := slices.Index(got, "a "+result), slices.Index(got, "b "+result)
		if first < 0 || second < first {
			t.Fatalf("observers of %s = %v, want a before b", result, got)
		}
	}
	for range 3 {
		if err := receive(t, "recursive send", banned); errcode.Of(err) != errcode.FailedPrecondition {
			t.Fatalf("recursive send error = %v", err)
		}
	}

	// 3. 被拒绝的消息不到达平台。
	b.expect("alice", "/reject")
	if sends := b.platform.sends(); len(sends) != 3 {
		t.Fatalf("rejected message reached the platform: %+v", sends)
	}
}

// TestButtonClick 验证按钮令牌绑定原插件和载荷，权限按当前点击者判断。
func TestButtonClick(t *testing.T) {
	type choice struct {
		Value string `json:"value"`
	}
	action := buttonapi.Define[choice]("choose")
	var clicks journal
	plugin := func(id string) development.Component {
		p := sdk.NewPlugin()
		p.Command("menu-" + id).Handle(func(*sdk.CommandContext) (message.Content, error) {
			return message.Chain{message.Text("menu"), message.Buttons([]message.Button{action.Button("Choose", choice{Value: "kept"})})}, nil
		})
		buttonapi.On(p, action).Permission(permissionapi.ChatAdmin).Handle(func(c *sdk.EventContext, value choice) error {
			clicks.add(id + ":" + c.Event().Actor.ExternalUserID + ":" + value.Value)
			return nil
		})
		p.Raw().Handle(func(*sdk.MessageContext) error { clicks.add(id + ":raw"); return nil })
		return native(id, p, componentresources.Resources{})
	}
	b := boot(t, setup{components: []development.Component{plugin("first"), plugin("second")}})
	b.expect("alice", "/menu-first", "menu")
	token := buttonTokens(t, b.platform.sends()[0].Chain)[0]
	elsewhere := click("alice", token, "loop.owner")
	elsewhere.Session = "loop:other"
	for _, test := range []struct {
		name  string
		event *message.Event
		want  []string
	}{
		{"owner", click("alice", token, "loop.owner"), []string{"first:alice:kept"}},
		{"another owner reuses the button", click("bob", token, "loop.owner"), []string{"first:bob:kept"}},
		{"ordinary user", click("bob", token), nil},
		{"another session", elsewhere, nil},
		{"unknown token", click("alice", "unknown", "loop.owner"), nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			b.inject(test.event)
			if got := clicks.take(); !slices.Equal(got, test.want) {
				t.Fatalf("clicks = %v, want %v", got, test.want)
			}
		})
	}
}

// TestConversationWait 验证多轮等待按用户隔离，并在超时或组件重启后释放。
func TestConversationWait(t *testing.T) {
	ended := make(chan error, 4)
	p := sdk.NewPlugin()
	ask := func(limit time.Duration) func(*sdk.CommandContext) error {
		return func(c *sdk.CommandContext) error {
			c.StopPropagation()
			return c.Continue(func(c *sdk.ContinuationContext) error {
				next, err := c.Wait(limit)
				if err != nil {
					ended <- err
					return nil
				}
				_, err = next.Send(message.Text(next.Event().Actor.ExternalUserID + " said " + next.Text()))
				return err
			})
		}
	}
	p.Command("ask").Handle(ask(waitLimit))
	p.Command("hurry").Handle(ask(20 * time.Millisecond))
	p.Raw().Handle(func(c *sdk.MessageContext) (message.Content, error) { return message.Text("raw " + c.Text()), nil })
	b := boot(t, setup{components: []development.Component{native("waiting", p, componentresources.Resources{})}})

	// 1. 两个用户交错等待，各自只取得自己的下一条消息。
	for _, user := range []string{"alice", "bob"} {
		if !b.say(user, "/ask").Waiting {
			t.Fatalf("%s is not waiting", user)
		}
	}
	b.expect("bob", "two", "bob said two")
	b.expect("alice", "one", "alice said one")
	b.expect("alice", "three", "raw three")

	// 2. 超时只结束等待，后续消息恢复普通处理。
	b.say("alice", "/hurry")
	if err := receive(t, "wait timeout", ended); errcode.Of(err) != errcode.DeadlineExceeded {
		t.Fatalf("wait timeout = %v", err)
	}
	b.expect("alice", "late", "raw late")

	// 3. 重启组件取消等待，恢复后不重放旧会话。
	b.say("alice", "/ask")
	if err := b.RestartDevelopment(t.Context(), "waiting", nil); err != nil {
		t.Fatal(err)
	}
	if err := receive(t, "wait cancellation", ended); err == nil {
		t.Fatal("restart completed the old wait")
	}
	b.expect("alice", "fresh", "raw fresh")
}

// TestCommandPolicy 验证平台权限、命令组继承，以及管理变更只影响后续调用。
func TestCommandPolicy(t *testing.T) {
	started, release := make(chan struct{}, 1), make(chan struct{})
	p := sdk.NewPlugin()
	p.Command("root").Permission(permissionapi.Admin).Handle(func(*sdk.CommandContext) (message.Content, error) { return message.Text("root"), nil })
	secure := p.Group("secure").Permission(permissionapi.ChatAdmin)
	secure.Command("leaf").Handle(func(*sdk.CommandContext) (message.Content, error) { return message.Text("leaf"), nil })
	secure.Command("hold").Permission(permissionapi.User).Handle(func(c *sdk.CommandContext) (message.Content, error) {
		started <- struct{}{}
		select {
		case <-release:
			return message.Text("finished"), nil
		case <-c.Done():
			return nil, c.Err()
		}
	})
	b := boot(t, setup{settings: map[string]any{"admins": []string{"loop:root"}}, components: []development.Component{native("policy", p, componentresources.Resources{})}})
	set := func(scope, override map[string]any) {
		t.Helper()
		body := map[string]any{"scope": scope}
		for name, value := range override {
			body[name] = value
		}
		b.admin(http.MethodPut, "/api/v1/plugins/policy/policies", body, http.StatusOK)
	}
	expect := func(allowed bool, text, reply string, permissions ...string) {
		t.Helper()
		got := replies(b.inject(incoming("alice", text, permissions...)))
		if allowed != slices.Equal(got, []string{reply}) || !allowed && slices.Contains(got, reply) {
			t.Fatalf("%s with %v = %q, allowed=%v", text, permissions, got, allowed)
		}
	}
	group := map[string]any{"kind": "group", "group": []string{"secure"}}
	leaf := map[string]any{"kind": "route", "route_id": "cmd.secure.leaf"}
	hold := map[string]any{"kind": "route", "route_id": "cmd.secure.hold"}

	// 1. 群主蕴含群管理员，但平台上报的权限不能冒充 Core 管理员。
	b.expect("root", "/root", "root")
	expect(false, "/root", "root", "loop.owner", "admin")
	expect(false, "/secure leaf", "leaf")
	expect(true, "/secure leaf", "leaf", "loop.owner")

	// 2. 停用命令组优先于子命令，权限则取最近的显式设置。
	set(leaf, map[string]any{"permissions": []string{"user"}, "enabled": true})
	expect(true, "/secure leaf", "leaf")
	set(group, map[string]any{"enabled": false})
	expect(false, "/secure leaf", "leaf", "loop.owner")
	set(group, map[string]any{"enabled": true})

	// 3. 收紧权限后新调用被拒，已开始的调用正常结束。
	running := b.submit(incoming("alice", "/secure hold"))
	receive(t, "running command", started)
	set(hold, map[string]any{"permissions": []string{"admin"}})
	expect(false, "/secure hold", "finished")
	close(release)
	if got := replies(receive(t, "finished command", running)); !slices.Equal(got, []string{"finished"}) {
		t.Fatalf("running command replies = %q", got)
	}
}

// createProfile 新建配置文件并返回其 ID。
func createProfile(b *bot, name string) string {
	b.t.Helper()
	b.admin(http.MethodPost, "/api/v1/profiles", map[string]any{"name": name, "color": "red"}, http.StatusOK)
	profiles := read[[]struct{ ID, Name string }](b, "/api/v1/profiles")
	for _, profile := range profiles {
		if profile.Name == name {
			return profile.ID
		}
	}
	b.t.Fatalf("profile %s is missing: %+v", name, profiles)
	return ""
}

// assignSession 将回环账号的会话绑定到配置文件。
func assignSession(b *bot, session, profile string) {
	b.t.Helper()
	b.admin(http.MethodPut, "/api/v1/profiles/assignments/sessions", map[string]any{"instance": loopInstance, "session": session, "profile": profile}, http.StatusOK)
}

// TestMessageFilter 验证触发方式和唤醒词按会话配置文件生效。
func TestMessageFilter(t *testing.T) {
	var calls journal
	p := sdk.NewPlugin()
	p.Command("ping").Handle(func(*sdk.CommandContext) error { calls.add("command"); return nil })
	p.On(eventapi.MessageCreated).ID("filtered").Filter(eventapi.MessageFilter{TriggersConfig: "chat.triggers", WakeWordsConfig: "chat.words"}).
		Rule(func(*sdk.RuleContext) (bool, error) { calls.add("rule"); return true, nil }, ruleapi.NotCommand()).
		Handle(func(*sdk.EventContext) error { calls.add("filtered"); return nil })
	b := boot(t, setup{components: []development.Component{native("filter", p, componentresources.Resources{ConfigSchema: []byte(`{"chat":{"type":"object","items":{
		"triggers":{"type":"list","profile":true,"options":["mention","private","wake_word"]},"words":{"type":"list","profile":true}}}}`)})}})
	profiles := map[string]string{}
	configure := func(chat string, triggers, words []string) {
		t.Helper()
		if profiles[chat] == "" {
			profiles[chat] = createProfile(b, chat)
			assignSession(b, "loop:"+chat, profiles[chat])
		}
		b.admin(http.MethodPatch, "/api/v1/profiles/"+profiles[chat]+"/plugins/filter",
			map[string]any{"overrides": map[string]any{"chat.triggers": triggers, "chat.words": words}}, http.StatusOK)
	}
	configure("words", []string{"wake_word"}, []string{"amber", "ping"})
	configure("mentions", []string{"mention"}, []string{"amber"})
	check := func(chat, text string, toMe bool, want ...string) {
		t.Helper()
		ev := incoming("alice", text)
		ev.Session, ev.Payload.(*message.CreatedPayload).ToMe = "loop:"+chat, toMe
		b.inject(ev)
		if got := calls.take(); !slices.Equal(got, want) {
			t.Fatalf("%s %q mention=%v: calls = %v, want %v", chat, text, toMe, got, want)
		}
	}
	// 过滤不匹配时 Core 不派发；已由命令处理的消息会派发，再由 NotCommand 拒绝。
	check("words", "ordinary", false)
	check("words", "prefix AMBER", false, "rule", "filtered")
	check("words", "/ping", false, "command", "rule")
	check("mentions", "prefix AMBER", false)
	check("mentions", "ordinary", true, "rule", "filtered")
	configure("words", []string{"wake_word"}, []string{"silver"})
	check("words", "amber", false)
	check("words", "silver", false, "rule", "filtered")
}

// TestSessionAccess 验证配置文件的会话范围同时限制收到的事件和主动发送。
func TestSessionAccess(t *testing.T) {
	var calls journal
	outgoing := make(chan struct{}, 1)
	results := make(chan error, 1)
	p := sdk.NewPlugin()
	p.PreEvent(eventapi.MessageCreated).ID("pre").Handle(func(_ *sdk.PreEventContext, payload *message.CreatedPayload) (*message.CreatedPayload, error) {
		calls.add("pre")
		return payload, nil
	})
	p.On(eventapi.MessageCreated).ID("event").Handle(func(*sdk.EventContext) error { calls.add("event"); return nil })
	p.Command("ping").Handle(func(*sdk.CommandContext) error { calls.add("command"); return nil })
	var stop context.CancelFunc
	p.OnReady(func(ctx context.Context) error {
		ctx, stop = context.WithCancel(context.WithoutCancel(ctx)) // 后台发送归插件所有，由 OnStop 结束。
		go func() {
			for {
				select {
				case <-outgoing:
					_, err := sendapi.Send(ctx, loopSession, message.Text("proactive"), sendapi.Via(loopInstance))
					results <- err
				case <-ctx.Done():
					return
				}
			}
		}()
		return nil
	})
	p.OnStop(func(context.Context) error { stop(); return nil })
	b := boot(t, setup{components: []development.Component{native("access", p, componentresources.Resources{})}})
	limited := createProfile(b, "limited")
	b.admin(http.MethodPut, "/api/v1/profiles/assignments/instances/"+loopInstance, map[string]any{"profile": limited}, http.StatusOK)
	for _, test := range []struct {
		name, mode, listed string
		allowed            bool
	}{
		{"all", "all", "", true},
		{"allow another session", "allow", "loop:group", false},
		{"allow this session", "allow", loopSession, true},
		{"deny this session", "deny", loopSession, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			sessions := []map[string]string{}
			if test.listed != "" {
				sessions = append(sessions, map[string]string{"instance": loopInstance, "session": test.listed})
			}
			b.admin(http.MethodPut, "/api/v1/profiles/"+limited+"/session-access", map[string]any{"mode": test.mode, "sessions": sessions}, http.StatusOK)
			checkSessionAccess(b, &calls, outgoing, results, test.allowed)
		})
	}
	assignSession(b, loopSession, "default")
	checkSessionAccess(b, &calls, outgoing, results, true)
}

// checkSessionAccess 核对默认会话当前能否收到事件并接受主动发送。
func checkSessionAccess(b *bot, calls *journal, outgoing chan<- struct{}, results <-chan error, allowed bool) {
	b.t.Helper()
	var want []string
	sends := len(b.platform.sends())
	if allowed {
		want = []string{"pre", "command", "event"}
		sends++
	}
	b.say("alice", "/ping")
	if got := calls.take(); !slices.Equal(got, want) {
		b.t.Fatalf("incoming calls = %v, want %v", got, want)
	}
	outgoing <- struct{}{}
	err := receive(b.t, "proactive send", results)
	if allowed != (err == nil) || !allowed && errcode.Of(err) != errcode.PermissionDenied {
		b.t.Fatalf("proactive send error = %v, allowed=%v", err, allowed)
	}
	if got := len(b.platform.sends()); got != sends {
		b.t.Fatalf("platform messages = %d, want %d", got, sends)
	}
}
