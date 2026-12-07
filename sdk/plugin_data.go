package sdk

import (
	"context"
)

// dataDir 从已就绪 Session 的 Bootstrap 读取持久数据目录；未就绪时 panic。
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

// packageDir 从已就绪 Session 的 Bootstrap 读取包目录；未就绪时 panic，库模式返回空串。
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
