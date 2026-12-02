//go:build unix

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	genresources "github.com/AlonaBot/AlonaBot/internal/generated"
	"github.com/AlonaBot/AlonaBot/internal/tune"
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

const (
	messageOrderAgent    = "message-order-agent"
	messageOrderListener = "message-order-listener"
	messageOrderSchema   = `{"triggers":{"type":"list","options":["mention","private","wake_word"],"default":[]},"wake_words":{"type":"list","default":[]}}`
	messageOrderConfig   = `{"triggers":["mention","private","wake_word"],"wake_words":["wake"]}`
)

func messageOrderPlugin(mode string) *sdk.Plugin {
	p := sdk.NewPlugin()
	genresources.Bind(p, genresources.Resources{ConfigSchema: []byte(messageOrderSchema)})
	if mode == messageOrderAgent {
		p.On(sdk.MessageCreated).
			Filter(sdk.MessageFilter{TriggersConfig: "triggers", WakeWordsConfig: "wake_words"}).
			Rule(sdk.NotCommand(), sdk.Any(sdk.ToMe(), func(c *sdk.RuleContext) (bool, error) {
				return c.ChatType() == message.ChatPrivate || strings.Contains(c.Text(), "wake"), nil
			}), func(c *sdk.RuleContext) (bool, error) {
				return c.Text() != "agent-rule-false", nil
			}).Handle(func(c *sdk.EventContext) error {
			if err := pipelineObserve("handler", "agent", c); err != nil {
				return err
			}
			if !strings.HasPrefix(c.Text(), "decline") {
				c.StopPropagation()
			}
			return nil
		})
		return p
	}
	observe := func(route string) func(*sdk.CommandContext) error {
		return func(c *sdk.CommandContext) error { return pipelineObserve("handler", route, c) }
	}
	p.Sub("commands").Group("tools").Command("ping").Alias("pong").Handle(observe("path"))
	p.Command("number").Args("value").Handle(func(c *sdk.CommandContext, _ int) error { return observe("number")(c) })
	p.Command("admin").Permission(sdk.Admin).Handle(observe("admin"))
	p.Regex(`^rx (\d+)$`).Handle(func(c *sdk.CommandContext) error {
		if !slices.Equal(c.Match(), []string{"rx 42", "42"}) {
			return fmt.Errorf("regex groups = %q", c.Match())
		}
		return observe("regex")(c)
	})
	p.Keyword("key").IgnoreCase().Handle(observe("keyword"))
	p.StartsWith("start").IgnoreCase().Handle(observe("start"))
	p.EndsWith("end").IgnoreCase().Handle(observe("end"))
	p.FullMatch("exact").IgnoreCase().Handle(observe("full"))
	p.Regex(`^rule-(false|error)$`).Rule(func(c *sdk.RuleContext) (bool, error) {
		if c.Text() == "rule-error" {
			return false, errors.New("text rule failed")
		}
		return false, nil
	}).Handle(observe("unexpected"))
	p.FullMatch("stop").Handle(func(c *sdk.CommandContext) error {
		c.StopPropagation()
		return observe("stop")(c)
	})
	p.Raw().Priority(-100).Rule(func(c *sdk.RuleContext) (bool, error) { return c.Text() != "raw-miss", nil }).Handle(observe("raw"))
	pattern := regexp.MustCompile(`observer-rule-false`)
	p.On(sdk.MessageCreated).ID("observer").Priority(-100).
		Filter(sdk.MessageFilter{ToMe: true, ChatTypes: []message.ChatType{message.ChatChannel}, WakeWordsConfig: "wake_words"}).
		Rule(func(c *sdk.RuleContext) (bool, error) { return !pattern.MatchString(c.Text()), nil }).
		Handle(func(c *sdk.EventContext) error { return pipelineObserve("handler", "observer", c) })
	return p
}

// TestAgentMessageOrder 经真实 Core、SQLite 和 stdio Session 验证全部命令匹配、消息过滤与 Agent 截断。
func TestAgentMessageOrder(t *testing.T) {
	h := newPipelineWithMessageConfig(t, t.TempDir(), tune.Defaults(), true, func(_ context.Context, _ string, ev *pb.Event) (json.RawMessage, error) {
		if ev.GetTarget().GetChatId() == "disabled-triggers" {
			return json.RawMessage(`{"triggers":[],"wake_words":["wake"]}`), nil
		}
		return json.RawMessage(messageOrderConfig), nil
	})
	h.install("listener", messageOrderListener)
	h.launch("listener", messageOrderListener, 0)
	for index, tc := range []struct {
		text     string
		chatType pb.ChatType
		toMe     bool
		want     []string
	}{
		{"before-agent", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"raw", "observer"}},
		{"hello", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"agent"}},
		{"/tools ping", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"path", "observer"}},
		{"/pong", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"path", "observer"}},
		{"/number invalid", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"observer"}},
		{"/admin", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"observer"}},
		{"rx 42", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"regex", "raw", "observer"}},
		{"a KEY here", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"keyword", "raw", "observer"}},
		{"START here", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"start", "raw", "observer"}},
		{"the END", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"end", "raw", "observer"}},
		{"EXACT", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"full", "raw", "observer"}},
		{"rule-false", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"agent"}},
		{"rule-error", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"agent"}},
		{"stop", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"stop"}},
		{"ordinary", pb.ChatType_CHAT_TYPE_GROUP, false, []string{"raw"}},
		{"private", pb.ChatType_CHAT_TYPE_PRIVATE, false, []string{"agent"}},
		{"wake hello", pb.ChatType_CHAT_TYPE_GROUP, false, []string{"agent"}},
		{"channel", pb.ChatType_CHAT_TYPE_CHANNEL, false, []string{"raw", "observer"}},
		{"decline", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"agent", "raw", "observer"}},
		{"decline observer-rule-false", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"agent", "raw"}},
		{"agent-rule-false", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"raw", "observer"}},
		{"raw-miss", pb.ChatType_CHAT_TYPE_GROUP, false, nil},
		{"disabled-triggers", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"raw", "observer"}},
		{"agent-disabled", pb.ChatType_CHAT_TYPE_GROUP, true, []string{"raw", "observer"}},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if tc.text == "agent-disabled" {
				enabled := false
				if err := h.store.PatchProfilePlugin(t.Context(), "default", "agent", &enabled, nil); err != nil {
					t.Fatal(err)
				}
			}
			eventID := fmt.Sprintf("message-order-%d", index)
			ev := &pb.Event{EventId: eventID, EventType: "message.created", ChatType: tc.chatType,
				Target: &pb.Target{AdapterId: "loop", AdapterInstanceId: pipelineInstanceID, AccountId: pipelineAccountID, ChatId: "group"},
				Actor:  &pb.Actor{ExternalUserId: "member", AdapterInstanceId: pipelineInstanceID},
				EventPayload: &pb.EventPayload{Kind: &pb.EventPayload_MessageCreated{MessageCreated: &pb.MessageCreatedPayload{
					PlatformMessageId: eventID, ToMe: tc.toMe, Chain: &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: tc.text}}}}}}}}}
			if tc.text == "disabled-triggers" {
				ev.Target.ChatId = tc.text
			}
			if err := h.assembly.router.Deliver(t.Context(), ev); err != nil {
				t.Fatal(err)
			}
			h.idle()
			var got []string
			for _, record := range h.snapshot() {
				if record.MessageID == eventID && record.Stage == "handler" {
					got = append(got, record.Route)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("handlers = %v, want %v", got, tc.want)
			}
			if tc.text == "rule-error" {
				h.mu.Lock()
				defer h.mu.Unlock()
				if !slices.ContainsFunc(h.outcomes, func(call pipelineOutcome) bool {
					return call.Request.GetEvent().GetEventId() == eventID && call.Code == pb.ErrorCode_ERROR_CODE_INTERNAL
				}) {
					t.Fatal("text Rule error was not returned")
				}
			}
		})
		if index == 0 {
			h.install("agent", messageOrderAgent)
			h.launch("agent", messageOrderAgent, 0)
		}
	}
}
