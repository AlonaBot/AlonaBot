// Package compact declares hooks for guiding and observing conversation compaction.
package compact

import (
	"github.com/AlonaBot/AlonaBot/sdk/agent/hook"
	"github.com/AlonaBot/AlonaBot/sdk/rpc"
)

// Trigger identifies what initiated compaction.
type Trigger string

const (
	// Auto marks compaction to fit a model window.
	Auto Trigger = "auto"
	// Manual marks /compact outside a run. Meta.Session is set and RunID is empty.
	Manual Trigger = "manual"
)

// Mode identifies how records leave the working context.
type Mode string

const (
	// Summary replaces records with a model summary.
	Summary Mode = "summary"
	// Trim drops records without using focus or producing a summary.
	Trim Mode = "trim"
)

// Record carries only text, with placeholders for media and concise tool summaries.
type Record struct {
	Speaker string    `json:"speaker,omitempty"`
	Role    hook.Role `json:"role"`
	Text    string    `json:"text"`
}

// Focus associates one earlier contribution with its authenticated plugin.
type Focus struct {
	PluginID string `json:"plugin_id"`
	Text     string `json:"text"`
}

// Input describes one selection, which may recur with different records on model fallback.
type Input struct {
	Meta          hook.Meta `json:"meta"`
	Trigger       Trigger   `json:"trigger"`
	Mode          Mode      `json:"mode"`
	Records       []Record  `json:"records"`
	Focus         string    `json:"focus,omitempty"`         // User's /compact focus.
	Contributions []Focus   `json:"contributions,omitempty"` // Earlier plugins in hook order.
}

// Patch appends one focus paragraph under the caller's identity. Empty adds nothing.
type Patch struct {
	AppendFocus string `json:"append_focus,omitempty"`
}

// Outcome reports only records removed by a published checkpoint.
type Outcome struct {
	Meta    hook.Meta `json:"meta"`
	Trigger Trigger   `json:"trigger"`
	Mode    Mode      `json:"mode"`
	Records []Record  `json:"records"`
	Summary string    `json:"summary"` // Empty for Trim.
}

// Before declares a required focus contributor. Optional skips call errors.
//
//	p.AgentHook(compact.Before, "memory").Optional().Handle(func(c *sdk.AgentHookContext, in compact.Input) (compact.Patch, error) {
//		return compact.Patch{AppendFocus: "Keep open questions."}, nil
//	})
//
// Register with a stable, nonempty id. See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func Before(id string) rpc.Method[Input, Patch] {
	return rpc.JSON[Input, Patch](localTarget("agent.hook.beforecompact", id))
}

// After observes a published checkpoint. Observer errors leave it intact.
//
//	p.AgentObserver(compact.After, "memory").Handle(func(c *sdk.AgentHookContext, out compact.Outcome) error {
//		slog.Info("The Agent published a checkpoint.", "removed_records", len(out.Records))
//		return nil
//	})
//
// Register with a stable, nonempty id. See [AI Hook].
//
// [AI Hook]: https://alonabot.github.io/en/docs/advanced/agent-hooks
func After(id string) rpc.Method[Outcome, hook.Observed] {
	return rpc.JSON[Outcome, hook.Observed](localTarget("agent.hook.aftercompact", id))
}

// localTarget joins a phase and ID as a local RPC target. An empty ID produces an invalid declaration.
func localTarget(stage, id string) string {
	if id == "" {
		return "/"
	}
	return "/" + stage + "." + id
}
