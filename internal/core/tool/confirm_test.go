package tool

import (
	"context"
	"errors"
	"sync"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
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
