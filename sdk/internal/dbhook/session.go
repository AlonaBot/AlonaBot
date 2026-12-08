// Package dbhook connects SDK types to configuration and database preparation.
//
// [ConfigView] resolves a subplugin view to prepared configuration.
// [Session] owns the database connection and any cached wrapper. The SDK
// passes the session in lifecycle and call contexts. [Connection] serializes
// opening with shutdown. [Register] and [Migrators] share the plugin's
// migration registrations without linking a database driver or ORM.
package dbhook

import (
	"context"
	"database/sql"
	"log/slog"
	"sync"
	"sync/atomic"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

// Session owns the managed connection for one component run. A nil descriptor
// marks the database as unavailable. mu protects the mutable fields.
type Session struct {
	mu         sync.Mutex
	descriptor *pb.DatabaseDescriptor
	db         *sql.DB
	gorm       any // Caches the wrapper without importing GORM.
}

type sessionContextKey struct{}

var defaultSession atomic.Pointer[Session]

// Logger defaults to slog.Default for standalone callers and is set by the SDK for component sessions.
var Logger = func(context.Context) *slog.Logger { return slog.Default() }

// New creates the database state for a component run. standalone makes it available to background calls in a standalone process.
func New(standalone bool) *Session {
	s := &Session{}
	if standalone {
		defaultSession.Store(s)
	}
	return s
}

// Context attaches the database session while preserving the parent cancellation and deadline.
func (s *Session) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, sessionContextKey{}, s)
}

// sessionFor uses the context session or falls back to the standalone default.
func sessionFor(ctx context.Context) *Session {
	if s, ok := ctx.Value(sessionContextKey{}).(*Session); ok {
		return s
	}
	return defaultSession.Load()
}

// Begin makes the database available with a descriptor that must remain unchanged.
func (s *Session) Begin(descriptor *pb.DatabaseDescriptor) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.descriptor = descriptor
}

// Connection returns the session database, opening it on the first successful call.
// The SDK owns the connection. open runs under the session lock and must not
// call back into Connection. An unavailable session fails with failed precondition.
func Connection(ctx context.Context, open func(context.Context, *pb.DatabaseDescriptor) (*sql.DB, error)) (*sql.DB, error) {
	s := sessionFor(ctx)
	if s == nil {
		return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: "plugin database session is not available"}
	}
	s.mu.Lock() // Shares the shutdown lock so a stopped session cannot reopen its database.
	defer s.mu.Unlock()
	if s.descriptor == nil {
		return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: "plugin database session is not available"}
	}
	if s.db != nil {
		return s.db, nil
	}
	db, err := open(ctx, s.descriptor)
	if err != nil {
		return nil, err
	}
	s.db = db
	return db, nil
}

// GORM returns the session's cached wrapper or calls wrap to create it.
// wrap runs under the connection lock. db must be the connection returned by
// [Connection] for the same ctx.
func GORM(ctx context.Context, db *sql.DB, wrap func() (any, error)) (any, error) {
	s := sessionFor(ctx)
	if s == nil {
		return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: "plugin database session is not available"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.descriptor == nil || s.db != db {
		return nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION, Message: "plugin database session has stopped"}
	}
	if s.gorm != nil {
		return s.gorm, nil
	}
	wrapped, err := wrap()
	if err != nil {
		return nil, err
	}
	s.gorm = wrapped
	return wrapped, nil
}

// Close clears the session's database state and closes the owned connection. Repeated calls succeed.
func (s *Session) Close() error {
	s.mu.Lock()
	db := s.db
	s.descriptor = nil
	s.db = nil
	s.gorm = nil
	s.mu.Unlock()
	defaultSession.CompareAndSwap(s, nil)
	if db != nil {
		return db.Close()
	}
	return nil
}
