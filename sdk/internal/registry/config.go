package registry

import (
	"context"
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
)

// PreparedConfig carries the parsed schema and its corresponding snapshot across the SDK package boundary.
type PreparedConfig[T any] struct {
	JSON        []byte
	Corrections []configschema.Correction
	Schema      *configschema.Schema
	Config      T
}

// PrepareConfig writes a prepared snapshot into a *PreparedConfig[config.Config].
var PrepareConfig func(context.Context, func(context.Context, json.RawMessage) (json.RawMessage, error), []byte, []byte, bool, any) error

// BindConfig installs a live resolver on a *config.Config.
var BindConfig func(target, resolve any)

// ProfileOverrides returns an independent copy of the active profile overrides.
var ProfileOverrides = func(context.Context) (map[string]map[string]json.RawMessage, error) {
	return nil, errcode.FailedPrecondition.New("plugin session is not ready")
}
