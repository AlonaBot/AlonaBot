package inproc

import (
	"net/url"
	"reflect"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

// AdapterEntry 返回组件工程的入口包路径，供宿主定位清单和配置资源。
// SDK 建造者的类型定义在 SDK 包里。宿主要找的是组件自己的资源，
// 因此先使用建造者创建时记下的入口包。自定义实现没有这个标记时，
// 才从它的具体类型或指针指向的类型找到包路径。
func AdapterEntry(owner any) string {
	if source, ok := owner.(interface{ pluginEntry() string }); ok {
		return source.pluginEntry()
	}
	typ := reflect.TypeOf(owner)
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	return typ.PkgPath()
}

// Runner 约定同进程启动与独立进程夹具共用的 SDK 入口。
type Runner[P, A any] interface {
	PluginResources(P, string) (componentresources.Binding, error)
	Plugin(P, *Launch) error
	PluginProcess(P, componentresources.Binding) error
	Adapter(A, *Launch) error
	AdapterProcess(A, componentresources.Binding) error
}

// Source 通过私有方法限定 SDK 启动入口的提供者。
type Source[R any] interface{ runner() R }

// Access 让 SDK 类型通过私有方法标识其无状态启动入口。
type Access[R any] struct{ entry string }

// NewAccess 保存插件构造时的入口包路径。
func NewAccess[R any](entry string) Access[R] { return Access[R]{entry: entry} }

// pluginEntry 返回插件构造时的入口包路径。
func (a Access[R]) pluginEntry() string { return a.entry }

// PluginEntry 读取插件绑定的入口包路径。
func PluginEntry(p interface{ pluginEntry() string }) string { return p.pluginEntry() }

// runner 返回与组件类型绑定的启动入口。
func (Access[R]) runner() R {
	var r R
	return r
}

// Entrypoints 从 SDK 类型的零值取得无状态启动入口，不构造业务组件。
// T 的零值必须能调用 runner。若方法由嵌入值提升，应传值类型：
// 空指针接收者会在进入方法前因解引用失败。
func Entrypoints[T Source[R], R any]() R {
	var source T
	return source.runner()
}

// AdapterMetadata 保存注册表声明，供独立 Bot 与开发启动共用。
type AdapterMetadata struct{ declaration componentresources.Metadata }

// BindMetadata 将构造时读取的资源保存在注册表中。
func BindMetadata(m componentresources.Metadata) AdapterMetadata {
	return AdapterMetadata{declaration: m}
}

// adapterDeclaration 返回注册表的原始声明。
func (m *AdapterMetadata) adapterDeclaration() *componentresources.Metadata { return &m.declaration }

// AdapterSource 提供已绑定 Adapter 的构建资源。
type AdapterSource interface {
	adapterDeclaration() *componentresources.Metadata
}

// AdapterDeclaration 读取绑定时选定的注册表声明。
func AdapterDeclaration(source AdapterSource) *componentresources.Metadata {
	return source.adapterDeclaration()
}

// RuntimeFunctionParts 从运行时符号还原组件入口包及函数名。
func RuntimeFunctionParts(name string) (pkgPath, function string) {
	start := strings.LastIndexByte(name, '/') + 1
	end := start + strings.IndexByte(name[start:], '.')
	// 仅包路径包含 Go 的转义，函数名须保持原样才能匹配声明。
	pkgPath, _ = url.PathUnescape(name[:end])
	return pkgPath, name[end:]
}
