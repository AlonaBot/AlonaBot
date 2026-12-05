package adapter

import (
	"net/http"

	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// ExtensionDeclaration 保存 Extension 从 Go 载荷类型推导的声明。
type ExtensionDeclaration = convert.ExtensionDeclaration

// Extension 声明平台专有片段，T 须为结构体；推导错误在 RunAdapter 注册前报告。
func Extension[T any](name string, version uint32) ExtensionDeclaration {
	return convert.DeclareExtension[T](name, version)
}

// ExtensionFrom 将共享定义的名称、版本、Schema、说明和示例投影为注册声明。
// 推导或示例编码错误保留到 Descriptor.Validate 和注册转换时返回。
func ExtensionFrom[T any](definition message.ExtensionDefinition[T]) ExtensionDeclaration {
	return convert.DeclareExtensionFrom(definition.Descriptor())
}

// EventDeclaration 保存 Event 从 Go 载荷类型推导的声明。
type EventDeclaration = convert.EventDeclaration

// Event 声明完整名的扩展事件，T 与插件侧 AdapterEvent 使用同一结构体类型。
func Event[T any](name string, version uint32) EventDeclaration {
	return convert.DeclareEvent[T](name, version)
}

// PermissionDeclaration 保存平台权限、隐含权限与展示文案键。
type PermissionDeclaration = convert.PermissionDeclaration

// HTTPAuth 指定 Adapter 路由的认证方式；零值要求 Core 会话。
type HTTPAuth int

// AuthPlatformToken 声明由 Adapter 校验公开路由的平台凭证。
const AuthPlatformToken HTTPAuth = 1

// AuthStatic 公开提供 GET 与 HEAD 静态资源，无需管理会话或平台凭证。
const AuthStatic HTTPAuth = 2

// PagePurpose 指定 WebUI 打开页面的场景；零值表示普通页面。
type PagePurpose string

// PageInstanceConfig 声明在添加或编辑 Adapter 账号时打开的页面。
const PageInstanceConfig PagePurpose = "instance_config"

// PageDescriptor 声明 HTTP 路由的页面标题与用途。
type PageDescriptor struct {
	Title   string // 缺少翻译时显示的英文标题。
	Purpose PagePurpose
}

// HTTPRoute 声明 SDK 托管的 HTTP 路由。
type HTTPRoute struct {
	Method  string
	Path    string
	Auth    HTTPAuth
	Handler http.Handler
	Page    *PageDescriptor // 非 nil 时登记页面；账号配置页面要求 GET 和零值 Auth。
}

// Descriptor 保存 Adapter 的能力、片段、权限、事件与动作声明。
type Descriptor struct {
	AdapterID    string
	Formats      []message.MessageFormat   // 标准格式的实际支持情况；省略的格式在查询时为 unknown。
	Combinations []message.CombinationRule // 供调用方查询的编排说明；Adapter 须在预检与发送中执行实际规则。
	Capabilities []message.Capability
	Extensions   []ExtensionDeclaration
	Permissions  []PermissionDeclaration
	Events       []EventDeclaration
	Actions      []ActionDeclaration
	HTTP         []HTTPRoute
}

// Validate 汇总平台声明的重复、名称归属、Schema 与示例错误。HTTP 路由由启动流程单独校验。
func (d *Descriptor) Validate() error {
	return convert.ValidateDescriptor(&convert.Descriptor{
		AdapterID: d.AdapterID, Formats: d.Formats, Combinations: d.Combinations,
		Capabilities: d.Capabilities, Extensions: d.Extensions, Permissions: d.Permissions,
		Events: d.Events, Actions: d.Actions,
	})
}
