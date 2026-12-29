package main

import (
	"testing"

	"github.com/AlonaBot/AlonaBot/plugintest"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	ruleapi "github.com/AlonaBot/AlonaBot/sdk/rule"
)

// TestEcho 验证回显示例对单段文本、混合消息链与 Raw 路由的回复及传播语义。
func TestEcho(t *testing.T) {
	h := plugintest.New(t).Plugin(New()).Start()
	user := plugintest.User{ID: "alice"}
	chat := plugintest.Private(user.ID)
	for _, content := range []message.Content{
		message.Text("hello"),
		message.Chain{message.Text("hel"), message.Mention("bob"), message.ImageURL("https://example.com/image.png"), message.Text("lo")},
	} {
		result := h.Message(chat, user, content)
		result.RequireReply(t, "hello")
		if len(result.Outcomes) != 2 {
			t.Fatalf("echo = %+v", result)
		}
	}

	// Raw 命中专属短语时调用 StopPropagation，仅回复一次且不再触发事件回声。
	rawResult := h.Text(chat, user, rawPhrase)
	if len(rawResult.Sends) != 1 {
		t.Fatalf("raw replies = %d, want 1", len(rawResult.Sends))
	}
}

// TestRawDoesNotConsumeCommand 验证无 Rule 的 Raw 监听不置位 CommandConsumed，后续 NotCommand 事件仍正常收到消息。
func TestRawDoesNotConsumeCommand(t *testing.T) {
	observer := sdk.NewPlugin()
	rawSeen := 0
	eventSeen := 0
	observer.Raw().ID("raw.observe").Handle(func(_ *sdk.MessageContext) error {
		rawSeen++
		return nil
	})
	observer.OnMessage().ID("event.after_raw").Rule(ruleapi.NotCommand()).Handle(func(_ *sdk.MessageContext) error {
		eventSeen++
		return nil
	})

	h := plugintest.New(t).Plugin(observer).Start()
	h.Text(plugintest.Group("g1"), plugintest.User{ID: "alice"}, "plain chat message")
	if rawSeen != 1 || eventSeen != 1 {
		t.Fatalf("rawSeen=%d eventSeen=%d, want 1 and 1", rawSeen, eventSeen)
	}
}
