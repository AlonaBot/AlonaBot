package tool

import (
	"context"
	"testing"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/wire"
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
