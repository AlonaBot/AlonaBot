package registry

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// DataDir returns the active component's data directory.
func DataDir(ctx context.Context) string {
	if directory, ok := ctx.Value(componentDirectoryKey{}).(string); ok {
		return directory
	}
	return bootstrap(ctx).GetPluginDataDir()
}

// PackageDir returns the active component's package directory. A standalone bot uses an empty path.
func PackageDir(ctx context.Context) string {
	if ctx.Value(componentDirectoryKey{}) != nil {
		return ""
	}
	return bootstrap(ctx).GetPackageDir()
}

type componentDirectoryKey struct{}

// WithComponentDirectory associates a standalone adapter directory with its callbacks.
func WithComponentDirectory(ctx context.Context, directory string) context.Context {
	return context.WithValue(ctx, componentDirectoryKey{}, directory)
}

// bootstrap requires readiness for both component directories.
func bootstrap(ctx context.Context) *pb.Bootstrap {
	session := componentFor(ctx)
	if session == nil {
		panic("plugin session is not ready")
	}
	active := session.active.Load()
	if active == nil || !active.Ready.Load() {
		panic("plugin session is not ready")
	}

	return active.Ack.GetBootstrap()
}
