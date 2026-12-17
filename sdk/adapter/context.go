package adapter

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/config"
)

// Context supplies one account's identity, configuration and host services.
// The embedded context is valid only while Start runs. A receiver that keeps
// running after Start returns needs its own cancellation. Stop that receiver
// before returning from Stop. Do not share Core with another account.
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
// Custom hosts and tests supply a live startup context and this account's
// Core client. Both sides see the same request byte slices, so do not modify
// them. A managed adapter receives its Context through Start.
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

// Config returns the settings prepared for this account at startup.
//
//	var cfg Config
//	if err := ctx.Config().Bind(&cfg); err != nil {
//		return nil, err
//	}
//
// This view contains only fields declared by the account schema. It does not
// read the adapter's process-wide plugin configuration. ConfigJSON can include
// extra keys. Either form can contain credentials, so do not log them.
//
// See [Validate accounts at startup].
//
// [Validate accounts at startup]: https://alonabot.github.io/en/docs/develop/adapter#validate-accounts-at-startup
func (c *Context) Config() config.Config { return c.settings }
