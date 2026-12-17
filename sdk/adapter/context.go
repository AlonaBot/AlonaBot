package adapter

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/config"
)

// Context carries one account's startup deadline, identity and host services.
// Use the embedded context only during startup. Stop owns the lifetime of background work.
type Context struct {
	context.Context
	Core
	InstanceID string
	Cursor     []byte
	ConfigJSON []byte // Includes undeclared fields; never log the account credentials.
	DataDir    string
	settings   config.Config
}

// NewContext combines the host's prepared request with the services for this account.
// Custom hosts and test fixtures can supply their own Core. Managed adapters receive
// a prepared Context directly in their start function.
func NewContext(ctx context.Context, req StartRequest, core Core) *Context {
	return &Context{
		Context: ctx, Core: core, InstanceID: req.InstanceID, Cursor: req.Cursor,
		ConfigJSON: req.ConfigJSON, DataDir: req.DataDir, settings: req.Config,
	}
}

// Config returns the schema-backed snapshot for this account, not the adapter process.
//
//	var cfg Config
//	if err := ctx.Config().Bind(&cfg); err != nil {
//	    return nil, err
//	}
func (c *Context) Config() config.Config { return c.settings }
