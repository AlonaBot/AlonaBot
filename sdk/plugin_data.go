package sdk

import (
	"context"
)

// dataDir returns the persistent directory from Bootstrap and panics before the Session is ready.
func dataDir(ctx context.Context) string {
	session := componentFor(ctx)
	if session == nil {
		panic("plugin session is not ready")
	}
	active := session.active.Load()
	if active == nil || !active.ready.Load() {
		panic("plugin session is not ready")
	}

	return active.ack.GetBootstrap().GetPluginDataDir()
}

// packageDir returns the package directory from Bootstrap, or an empty string when no package directory is available. It panics before readiness.
func packageDir(ctx context.Context) string {
	session := componentFor(ctx)
	if session == nil {
		panic("plugin session is not ready")
	}
	active := session.active.Load()
	if active == nil || !active.ready.Load() {
		panic("plugin session is not ready")
	}

	return active.ack.GetBootstrap().GetPackageDir()
}
