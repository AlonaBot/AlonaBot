package hook_test

import (
	"sync/atomic"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/agent/hook"
)

// ExampleBeforeCompact requests a focus paragraph only for summaries.
func ExampleBeforeCompact() {
	p := sdk.NewPlugin()
	p.AgentHook(hook.BeforeCompact, "story").Optional().Handle(func(_ *sdk.RPCContext, in hook.CompactInput) (hook.CompactPatch, error) {
		if in.Mode == hook.CompactTrim {
			return hook.CompactPatch{}, nil
		}
		return hook.CompactPatch{AppendFocus: "Keep each character's current location."}, nil
	})
}

// ExampleAfterCompact counts records after a checkpoint is published.
func ExampleAfterCompact() {
	p := sdk.NewPlugin()
	var removed atomic.Int64
	p.AgentObserver(hook.AfterCompact, "stats").Handle(func(_ *sdk.RPCContext, in hook.CompactOutcome) error {
		removed.Add(int64(len(in.Records)))
		return nil
	})
}
