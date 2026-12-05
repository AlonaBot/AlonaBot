package sdk

import (
	"context"

	componentapi "github.com/AlonaBot/AlonaBot/sdk/component"
)

// PluginDataDir 返回 ctx 所属插件 Session 的数据目录绝对路径。
// 传入 Handler 或生命周期回调的 ctx 及其派生 context；独立进程可使用默认 Session。
// Session 就绪前调用会 panic；目录中的文件跨 restart 保留，随卸载的数据清理选项删除。
//
// Deprecated: 使用 component.DataDir。
func PluginDataDir(ctx context.Context) string { return componentapi.DataDir(ctx) }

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

// PackageDir 返回 ctx 所属插件 Session 的包目录绝对路径，可读取随包的 assets/ 文件。
// 传入 Handler 或生命周期回调的 ctx 及其派生 context；独立进程可使用默认 Session。
// Session 就绪前调用会 panic；库模式返回空串，调用方需自行降级。
//
// Deprecated: 使用 component.PackageDir。
func PackageDir(ctx context.Context) string { return componentapi.PackageDir(ctx) }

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
