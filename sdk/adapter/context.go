package adapter

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/config"
)

// Context supplies one account's identity, configuration and host services.
// The embedded context expires with Start. A long-lived receiver needs its
// own cancellation and must finish before Stop returns. Use Core only for
// the account that received it.
type Context struct {
	context.Context
	Core
	InstanceID string // Configured instance name, not the platform's account ID.
	Cursor     []byte // Opaque resume position from the last committed update.
	ConfigJSON []byte // Includes undeclared fields; never log the account credentials.
	DataDir    string // Shared by this adapter's accounts; namespace files by InstanceID.
	settings   config.Config
}

// NewContext combines a prepared account request and its host services.
//
//	account := adapter.NewContext(ctx, req, core)
//
// Custom hosts and tests must supply a live startup context and the
// account's own Core. The request's byte slices are shared, not copied;
// treat them as read-only. Managed adapters receive this value in Start.
//
// See [Adapter and Instance interfaces].
//
// [Adapter and Instance interfaces]: https://alonabot.github.io/en/docs/develop/adapter#adapter-and-instance-interfaces
func NewContext(ctx context.Context, req StartRequest, core Core) *Context {
	return &Context{
		Context: ctx, Core: core, InstanceID: req.InstanceID, Cursor: req.Cursor,
		ConfigJSON: req.ConfigJSON, DataDir: req.DataDir, settings: req.Config,
	}
}

// Config returns the schema-backed snapshot for this account.
//
//	var cfg Config
//	if err := ctx.Config().Bind(&cfg); err != nil {
//		return nil, err
//	}
//
// This is not the process-wide plugin configuration. Only declared
// fields are visible here. The raw ConfigJSON can contain additional
// keys and credentials; do not log either representation.
//
// See [Validate accounts at startup].
//
// [Validate accounts at startup]: https://alonabot.github.io/en/docs/develop/adapter#validate-accounts-at-startup
func (c *Context) Config() config.Config { return c.settings }
