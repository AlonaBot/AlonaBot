// Package visible builds and combines checks for the Visible method of [sdk.Plugin.Tool].
// Write a custom [sdk.VisibilityCheck] for conditions that depend on plugin state.
//
// See [Register an AI tool].
//
// [Register an AI tool]: https://alonabot.github.io/en/docs/advanced/services#register-an-ai-tool
package visible

import (
	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/internal/rules"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

// Private matches private chats.
//
//	p.Tool("lookup").Description("Look up a record").Visible(visible.Private()).
//		Handle(func(c *sdk.ToolContext, query struct{ ID string `json:"id"` }) (string, error) {
//			return "", nil
//		})
func Private() sdk.VisibilityCheck { return rules.Private[*sdk.VisibilityContext]() }

// Group matches group chats.
//
//	p.Tool("lookup").Description("Look up a record").Visible(visible.Group()).
//		Handle(func(c *sdk.ToolContext, query struct{ ID string `json:"id"` }) (string, error) {
//			return "", nil
//		})
func Group() sdk.VisibilityCheck { return rules.Group[*sdk.VisibilityContext]() }

// Has matches callers who satisfy permission p.
//
//	p.Tool("lookup").Description("Look up a record").Visible(visible.Has(permission.Admin)).
//		Handle(func(c *sdk.ToolContext, query struct{ ID string `json:"id"` }) (string, error) {
//			return "", nil
//		})
func Has(p permission.Permission) sdk.VisibilityCheck { return rules.Has[*sdk.VisibilityContext](p) }

// FromAdapterIDs matches any of the supplied Adapter IDs.
// It copies ids. An empty list never matches; an invalid ID returns nil, which Run rejects.
//
//	p.Tool("lookup").Description("Look up a record").Visible(visible.FromAdapterIDs("telegram", "onebot11")).
//		Handle(func(c *sdk.ToolContext, query struct{ ID string `json:"id"` }) (string, error) {
//			return "", nil
//		})
func FromAdapterIDs(ids ...string) sdk.VisibilityCheck {
	return rules.FromAdapterIDs[*sdk.VisibilityContext](ids...)
}

// Any stops at the first match or error. An empty list never matches.
// A nil check returns a nil combination, which Run rejects.
//
//	p.Tool("lookup").Description("Look up a record").
//		Visible(visible.Any(visible.Private(), visible.Has(permission.Admin))).
//		Handle(func(c *sdk.ToolContext, query struct{ ID string `json:"id"` }) (string, error) {
//			return "", nil
//		})
func Any(checks ...sdk.VisibilityCheck) sdk.VisibilityCheck { return rules.Any(checks...) }

// All stops at the first mismatch or error. An empty list always matches.
// A nil check returns a nil combination, which Run rejects.
//
//	p.Tool("lookup").Description("Look up a record").
//		Visible(visible.All(visible.Group(), visible.Has(permission.ChatAdmin))).
//		Handle(func(c *sdk.ToolContext, query struct{ ID string `json:"id"` }) (string, error) {
//			return "", nil
//		})
func All(checks ...sdk.VisibilityCheck) sdk.VisibilityCheck { return rules.All(checks...) }
