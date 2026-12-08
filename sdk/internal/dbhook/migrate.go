package dbhook

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// LedgerTable names the migration ledger shared by SQL and GORM.
const LedgerTable = "_alonabot_migrations"

// LedgerDDL defines the persisted migration ledger schema.
const LedgerDDL = "CREATE TABLE IF NOT EXISTS " + LedgerTable + " (id INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)"

// Migrator holds one migration registration. Check validates it without performing I/O.
type Migrator struct {
	Mode  pb.MigrationMode
	Check func() error
	Run   func(context.Context) (*pb.MigrationState, error)
}

// State holds migration registrations on a plugin and tracks whether registration is closed.
type State struct {
	migrators []Migrator
	frozen    atomic.Bool
}

// migrationState returns the migration state shared by registration and lookup.
func (s *State) migrationState() *State { return s }

type owner interface{ migrationState() *State }

// Register adds a migration registration. It panics if frozen. Validate reports duplicate registrations.
func Register(p owner, m Migrator) {
	s := p.migrationState()
	if s.frozen.Load() {
		panic("plugin registration is closed after Run starts")
	}
	s.migrators = append(s.migrators, m)
}

// Freeze closes migration registration on the plugin.
func Freeze(p owner) { p.migrationState().frozen.Store(true) }

// Migrators returns the migration registrations held by the plugin.
func Migrators(p owner) []Migrator { return p.migrationState().migrators }

// Validate checks that at most one migration entry point was registered and reports declaration errors.
func Validate(p owner) error {
	list := Migrators(p)
	var errs []error
	if len(list) > 1 {
		errs = append(errs, fmt.Errorf("plugin has multiple migration registrations"))
	}
	for _, m := range list {
		errs = append(errs, m.Check())
	}
	return errors.Join(errs...)
}
