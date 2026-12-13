package integration

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/development"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/history"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// SupportsHistory 只为回环群聊声明历史能力。
func (*loopAccountInstance) SupportsHistory(chat message.ChatType) bool {
	return chat == message.ChatGroup
}

// PullHistory 模拟平台继续返回已撤回的原消息。
func (*loopAccountInstance) PullHistory(context.Context, history.PullRequest) (*history.Page, error) {
	return &history.Page{Records: []history.Record{{PlatformMessageID: "1", Time: time.Now(), Chain: message.Chain{message.Text("same")}}}}, nil
}

// TestMessageArchive 验证跨插件归档、回流去重、补拉墓碑和可信父事件清除。
func TestMessageArchive(t *testing.T) {
	type result struct {
		page   *history.Page
		record *history.Record
		err    error
	}
	answers := make(chan result, 1)
	p := sdk.NewPlugin()
	p.Command("emit").Handle(func(*sdk.CommandContext) (message.Content, error) { return message.Text("same"), nil })
	reader := sdk.NewPlugin()
	reader.Command("archive").Args("action").Handle(func(c *sdk.CommandContext, action string) error {
		var out result
		switch action {
		case "clear":
			out.err = history.ClearCurrent(c)
		case "get":
			out.record, out.err = history.Get(c, c.Session(), "1")
		case "pull":
			out.page, out.err = history.Pull(c, history.PullRequest{Session: c.Session()})
		default:
			out.page, out.err = history.Query(c, history.QueryRequest{Session: c.Session(), Keyword: "same"})
		}
		answers <- out
		return nil
	})
	b := boot(t, setup{settings: map[string]any{"admins": []string{"loop:root"}}, components: []development.Component{native("emitter", p, componentresources.Resources{}), native("reader", reader, componentresources.Resources{})}})
	ask := func(user, action string, want errcode.Code) result {
		t.Helper()
		b.expect(user, "/archive "+action)
		out := receive(t, "archive result", answers)
		if want == 0 && out.err != nil || want != 0 && errcode.Of(out.err) != want {
			t.Fatalf("%s: %v, want %v", action, out.err, want)
		}
		return out
	}
	ask("alice", "query", errcode.FailedPrecondition)
	if page := ask("alice", "pull", 0).page; page.Enabled || len(page.Records) != 1 {
		t.Fatal(page)
	}
	b.admin(http.MethodPut, "/api/v2/profiles/default/history", map[string]any{"enabled": true}, http.StatusOK)
	b.expect("alice", "/emit", "same")
	for _, id := range []string{"1", "2"} {
		ev := incoming(loopAccount, "same")
		ev.OccurredAt = time.Now()
		ev.Payload.(*message.CreatedPayload).PlatformMessageID = id
		b.inject(ev)
	}
	if page := ask("alice", "query", 0).page; len(page.Records) != 2 || !page.Records[0].Outgoing {
		t.Fatal(page)
	}
	ev := incoming("alice", "")
	ev.Type = "message.deleted"
	ev.Payload = &message.DeletedPayload{PlatformMessageIDs: []string{"1"}}
	b.inject(ev)
	if page := ask("alice", "pull", 0).page; len(page.Records) != 1 || !page.Records[0].Deleted {
		t.Fatal(page)
	}
	if record := ask("alice", "get", 0).record; !record.Deleted || record.Chain != nil {
		t.Fatal(record)
	}
	ask("alice", "clear", errcode.PermissionDenied)
	if page := ask("alice", "query", 0).page; len(page.Records) != 1 {
		t.Fatal(page)
	}
	ask("root", "clear", 0)
	if page := ask("alice", "query", 0).page; len(page.Records) != 0 {
		t.Fatal(page)
	}
}
