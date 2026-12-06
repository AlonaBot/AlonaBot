//go:build unix

package app

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/sdk"
	eventapi "github.com/AlonaBot/AlonaBot/sdk/event"
	ruleapi "github.com/AlonaBot/AlonaBot/sdk/rule"
)

const messageFilterMode = "message-filter"

const messageFilterSchema = `{
  "chat": {"type":"object", "items":{
    "triggers":{"type":"list","profile":true, "options":["mention", "private", "wake_word"]},
    "words":{"type":"list","profile":true}
  }}
}`

// messageFilterPlugin 同时登记普通事件路由与带 Core 过滤、SDK Rule 的事件路由，以对照派发结果。
func messageFilterPlugin() *sdk.Plugin {
	p := sdk.NewPlugin()

	p.Command("ping").Handle(func(c *sdk.CommandContext) error { return pipelineObserve("handler", "cmd.ping", c) })
	p.On(eventapi.MessageCreated).ID("filtered").
		Filter(eventapi.MessageFilter{TriggersConfig: "chat.triggers", WakeWordsConfig: "chat.words"}).
		Rule(ruleapi.NotCommand()).Handle(func(c *sdk.EventContext) error { return pipelineObserve("handler", "filtered", c) })
	p.On(eventapi.MessageCreated).ID("plain").Handle(func(c *sdk.EventContext) error { return pipelineObserve("handler", "plain", c) })
	return p
}

// TestMessageFilter 验证真实 stdio 组件的过滤声明和会话 Profile 对 Handler 派发的影响。
func TestMessageFilter(t *testing.T) {
	const pluginID = "filtered-plugin"

	// 1. 启动组件并为两个会话配置独立的 Profile。
	h := newPipeline(t, true)
	h.install(pluginID, messageFilterMode)
	c := h.launch(pluginID, messageFilterMode, 0)
	setFilter := func(id, trigger, words string) {
		t.Helper()
		values := map[string]json.RawMessage{
			"chat.triggers": json.RawMessage(trigger),
			"chat.words":    json.RawMessage(words),
		}
		if err := h.store.PatchProfilePlugin(t.Context(), id, pluginID, nil, values, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, chat := range []string{"first", "second"} {
		if err := h.store.CreateProfile(t.Context(), state.Profile{ID: chat, Name: chat}, "", nil); err != nil {
			t.Fatal(err)
		}
		if err := h.store.AssignProfile(t.Context(), pipelineInstanceID, "loop:"+chat, chat); err != nil {
			t.Fatal(err)
		}
	}
	setFilter("first", `["wake_word"]`, `["amber","ping"]`)
	setFilter("second", `["mention"]`, `["amber"]`)

	// 2. 核对组件公开的路由声明及各会话实际收到的请求。
	routes := c.endpoint.Routes()
	i := slices.IndexFunc(routes, func(route *pb.RouteDescriptor) bool { return route.GetRouteId() == "filtered" })
	if i < 0 || routes[i].GetEvent().GetMessageFilter().GetTriggersConfig() != "chat.triggers" ||
		routes[i].GetEvent().GetMessageFilter().GetWakeWordsConfig() != "chat.words" || !routes[i].GetEvent().GetRule().GetHasCustomRule() {
		t.Fatal("activated route is missing filter paths or custom Rule")
	}
	for n, tc := range []struct {
		name, chat, text           string
		toMe, override             bool
		wantRequests, wantHandlers []string
	}{
		{"miss", "first", "ordinary", false, false, []string{"plain"}, []string{"plain"}},
		{"wake word", "first", "prefix AMBER", false, false, []string{"filtered", "plain"}, []string{"filtered", "plain"}},
		{"other chat does not use wake word", "second", "prefix AMBER", false, false, []string{"plain"}, []string{"plain"}},
		{"other chat selects mention", "second", "ordinary", true, false, []string{"filtered", "plain"}, []string{"filtered", "plain"}},
		{"SDK rejects consumed command", "first", "/ping", false, false, []string{"cmd.ping", "filtered", "plain"}, []string{"cmd.ping", "plain"}},
		{"override replaces old word", "first", "amber", false, true, []string{"plain"}, []string{"plain"}},
		{"override matches new word", "first", "silver", false, true, []string{"filtered", "plain"}, []string{"filtered", "plain"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.override {
				setFilter("first", `["wake_word"]`, `["silver"]`)
			}
			eventID := fmt.Sprintf("filter-%d", n)
			chain := &pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: tc.text}}}}}
			ev := &pb.Event{EventId: eventID, EventType: "message.created", ChatType: pb.ChatType_CHAT_TYPE_GROUP,
				Target: &pb.Target{AdapterId: "loop", AdapterInstanceId: pipelineInstanceID, AccountId: pipelineAccountID, ChatId: tc.chat},
				Actor:  &pb.Actor{ExternalUserId: "user", AdapterInstanceId: pipelineInstanceID},
				EventPayload: &pb.EventPayload{Kind: &pb.EventPayload_MessageCreated{MessageCreated: &pb.MessageCreatedPayload{
					PlatformMessageId: eventID, ToMe: tc.toMe, Chain: chain}}}}
			if err := h.assembly.router.Deliver(t.Context(), ev); err != nil {
				t.Fatal(err)
			}
			h.idle()
			h.mu.Lock()
			defer h.mu.Unlock()
			var requests, handlers []string
			for _, call := range h.outcomes {
				if call.Request.GetEvent().GetEventId() != eventID {
					continue
				}
				route := call.Request.GetRouteId()
				requests = append(requests, route)
				wantConsumed := tc.text == "/ping" && route != "cmd.ping"
				if call.Code != pb.ErrorCode_ERROR_CODE_UNSPECIFIED || call.Request.GetContext().GetCommandConsumed() != wantConsumed ||
					call.Outcome.GetMatched() != (tc.text != "/ping" || route != "filtered") {
					t.Fatalf("%s: code=%v consumed=%v matched=%v", route, call.Code, call.Request.GetContext().GetCommandConsumed(), call.Outcome.GetMatched())
				}
			}
			for _, record := range h.records {
				if record.Stage == "handler" && record.MessageID == eventID {
					handlers = append(handlers, record.Route)
					if record.Text != tc.text {
						t.Errorf("handler text = %q, want %q", record.Text, tc.text)
					}
				}
			}
			if !slices.Equal(requests, tc.wantRequests) || !slices.Equal(handlers, tc.wantHandlers) {
				t.Fatalf("requests=%v handlers=%v; want %v and %v", requests, handlers, tc.wantRequests, tc.wantHandlers)
			}
		})
	}
}

// messageFilterResources 返回该进程夹具的显式构建资源。
func messageFilterResources() componentresources.Resources {
	return componentresources.Resources{ConfigSchema: []byte(messageFilterSchema)}
}
