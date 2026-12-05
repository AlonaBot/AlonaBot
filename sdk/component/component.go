// Package component 读取已就绪组件的数据目录与包目录。
package component

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// DataDir 返回 ctx 所属组件的数据目录；就绪前调用会 panic。
// ctx 应来自 Handler 或生命周期及其派生 context，独立进程可使用默认 Session。
func DataDir(ctx context.Context) string { return registry.DataDir(ctx) }

// PackageDir 返回组件包目录；就绪前调用会 panic，库模式返回空串。
func PackageDir(ctx context.Context) string { return registry.PackageDir(ctx) }
