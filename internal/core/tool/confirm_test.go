package tool

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter/memory"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

// TestVoidConfirmations 验证作废后迟到的同意不会放行，其他父调用的确认照常生效。
func TestVoidConfirmations(t *testing.T) {
	i := &invoker{pending: make(map[string]*confirmation), voided: make(map[*router.Invocation]int)}
	parent, other := &router.Invocation{}, &router.Invocation{}
	actor := &pb.Actor{AdapterInstanceId: "test", ExternalUserId: "owner"}
	add := func(id string, parent *router.Invocation) *confirmation {
		ctx, cancel := context.WithCancel(t.Context())
		i.pending[id] = &confirmation{ctx: ctx, cancel: cancel, parent: parent, actor: actor, decision: make(chan bool, 1)}
		return i.pending[id]
	}
	stale, kept := add("stale", parent), add("kept", other)

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		i.void(ctx, router.Caller{}, &wire.Inbound{ParentAttach: parent})
	}()
	<-stale.ctx.Done()
	if _, err := i.decideConfirmation(t.Context(), "stale", true, "admin"); !errors.Is(err, ErrConfirmationGone) {
		t.Fatalf("decision after void: %v", err)
	}

	for _, id := range []string{"stale", "kept"} {
		i.clicked(t.Context(), id, true, &pb.Event{Actor: actor})
	}
	if len(stale.decision) != 0 || len(kept.decision) != 1 || kept.ctx.Err() != nil {
		t.Fatal("void must end only the undecided confirmation of its own parent")
	}

	stop()
	<-done
	if len(i.voided) != 0 {
		t.Fatal("void must stop refusing new confirmations when its request ends")
	}
}

// TestConfirmationDecisionRace 验证管理审批、平台按钮与父调用作废共用一次性状态。
func TestConfirmationDecisionRace(t *testing.T) {
	i := &invoker{pending: make(map[string]*confirmation), voided: make(map[*router.Invocation]int)}
	parent := &router.Invocation{}
	actor := &pb.Actor{AdapterInstanceId: "test", ExternalUserId: "owner"}
	ctx, cancel := context.WithCancel(t.Context())
	record := &confirmation{id: "confirm", ctx: ctx, cancel: cancel, parent: parent, actor: actor, caller: router.Caller{PluginID: "plugin"}, decision: make(chan bool, 1)}
	i.pending[record.id] = record

	defer cancel()
	var wait sync.WaitGroup
	var decisions [2]error
	for index, allow := range []bool{true, false} {
		wait.Go(func() { _, decisions[index] = i.decideConfirmation(t.Context(), record.id, allow, "admin") })
	}
	wait.Go(func() { i.clicked(t.Context(), record.id, false, &pb.Event{Actor: actor}) })
	wait.Go(func() {
		ctx, stop := context.WithCancel(t.Context())
		stop()
		i.void(ctx, router.Caller{}, &wire.Inbound{ParentAttach: parent})
	})
	wait.Wait()
	if _, err := i.decideConfirmation(t.Context(), record.id, true, "admin"); !errors.Is(err, ErrConfirmationGone) {
		t.Fatalf("repeat decision: %v", err)
	}
	if ctx.Err() != nil && len(record.decision) != 0 || ctx.Err() == nil && len(record.decision) != 1 {
		t.Fatal("void and decision must be mutually exclusive")
	}
	for index, err := range decisions {
		if err != nil && !errors.Is(err, ErrConfirmationGone) {
			t.Fatal(err)
		}
		if err == nil && (decisions[1-index] == nil || len(record.decision) != 1 || <-record.decision != (index == 0)) {
			t.Fatal("only the winning decision may reach the waiter")
		}
	}
}

// TestOneBotConfirmation 验证只有原会话的发起者可处理一次，普通插件无法代替模型授权。
func TestOneBotConfirmation(t *testing.T) {
	routes := router.New(router.Options{Agent: func(context.Context) (string, error) { return "agent", nil }})
	caller := router.NewCaller("agent", "live")
	routes.Attach(activeAgentFixture{id: "agent"}, caller)
	registry := adapter.NewRegistry()
	bot := memory.New(oneBot11, "test", "bot")
	if err := registry.Add(bot); err != nil {
		t.Fatal(err)
	}
	c := &Catalog{router: routes}
	i := &invoker{catalog: c, options: InvokeOptions{Adapters: registry, ConfirmTimeout: time.Second, DefaultLocale: func() string { return "zh-CN" }}, pending: make(map[string]*confirmation), voided: make(map[*router.Invocation]int)}
	c.invoker = i
	actor := &pb.Actor{AdapterInstanceId: "test", ExternalUserId: "owner"}
	target := &pb.Target{AdapterId: oneBot11, AdapterInstanceId: "test", ChatId: "room"}
	parent := &router.Invocation{Event: &pb.Event{Actor: actor}, DefaultTarget: target}
	ask := func(from router.Caller, model string) *pb.ErrorInfo {
		_, safe := i.ask(t.Context(), from, parent, "test.tool", "{}", true, model)
		return safe
	}
	for _, from := range []router.Caller{router.NewCaller("plugin", "live"), router.NewCaller("agent", "expired")} {
		if safe := ask(from, "model"); safe.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED {
			t.Fatalf("invalid approval: %v", safe)
		}
	}
	if safe := ask(caller, "model"); safe != nil {
		t.Fatal(safe)
	}
	for _, verb := range []string{"允许", "拒绝"} {
		bot.SetSendFunc(func(_ *pb.Target, chain *pb.MessageChain) (*pb.SendResult, *pb.ErrorInfo) {
			id := c.PendingConfirmations()[0].ID
			if !strings.Contains(chain.GetSegments()[0].GetText().GetText(), verb+" "+id) {
				t.Errorf("missing reply instruction: %v", chain)
			}
			ev := &pb.Event{AdapterId: new(oneBot11), AdapterInstanceId: new("test"), EventType: "message.created", Target: target, Actor: &pb.Actor{AdapterInstanceId: "test", ExternalUserId: "other"}, EventPayload: &pb.EventPayload{Kind: &pb.EventPayload_MessageCreated{MessageCreated: &pb.MessageCreatedPayload{Chain: textChain(verb + " " + id)}}}}
			c.InterceptReply(t.Context(), ev)
			ev.Actor = actor
			ev.Target = &pb.Target{AdapterInstanceId: "test", ChatId: "elsewhere"}
			c.InterceptReply(t.Context(), ev)
			ev.Target = target
			if !c.InterceptReply(t.Context(), ev) || c.InterceptReply(t.Context(), ev) {
				t.Error("expected one matching reply")
			}
			return &pb.SendResult{PrimaryPlatformMessageId: new("prompt")}, nil
		})
		if safe := ask(caller, ""); (verb == "允许" && safe != nil) || (verb == "拒绝" && safe.GetCode() != pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED) {
			t.Fatalf("%s: %v", verb, safe)
		}
	}
	bot.SetSendFunc(nil)
	i.options.ConfirmTimeout = time.Millisecond
	if safe := ask(caller, ""); safe.GetCode() != pb.ErrorCode_ERROR_CODE_DEADLINE_EXCEEDED || len(c.PendingConfirmations()) != 0 {
		t.Fatalf("timeout: %v", safe)
	}
}
