package inproc

import (
	"reflect"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
)

// PluginEntry 由 SDK 初始化时登记，返回插件对象在构造时记录的入口。
var PluginEntry func(any) string

// PluginResources 由 SDK 提供插件的普通构建资源。
var PluginResources func(any, string) (componentresources.Binding, error)

// AdapterResources 由 SDK 提供适配器注册表的普通构建资源。
var AdapterResources func(any, string) (componentresources.Binding, error)

// AdapterEntry 返回 Adapter 具体实现所属的包路径。
func AdapterEntry(owner any) string {
	typ := reflect.TypeOf(owner)
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	return typ.PkgPath()
}

// Plugin 由 SDK 初始化时登记，使用显式启动参数运行插件。
var Plugin func(any, *Launch) error

// PluginProcess 让复用测试二进制的进程夹具显式传入资源，并走独立进程启动路径。
var PluginProcess func(any, componentresources.Binding) error

// Adapter 由 SDK 初始化时登记，使用显式启动参数运行 Adapter。
// 通过接口调用，使仅导入 SDK 的插件可裁剪同进程 Adapter 实现。
var Adapter interface {
	// Run 使用本次显式启动参数运行 Adapter，返回其完整运行结果。
	Run(any, *Launch) error

	// RunProcess 让复用测试二进制的 Adapter 夹具沿独立进程路径启动。
	RunProcess(any, componentresources.Binding) error
}
