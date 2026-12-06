package main

import (
	"testing"

	"github.com/AlonaBot/AlonaBot/plugintest"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// TestEcho 验证回显示例对单段文本和混合消息链的回复及处理结果。
func TestEcho(t *testing.T) {
	h := plugintest.Start(t, plugintest.Plugin(New()))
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
}
