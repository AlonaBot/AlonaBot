package adapter

import (
	"net/http"
	"slices"

	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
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

// EventDeclaration 保留 event.Definition 从 Go 载荷类型推导的声明身份。
type EventDeclaration = event.Declaration

// PermissionDeclaration 保存平台权限、隐含权限与展示文案键。
type PermissionDeclaration = permission.Declaration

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
}

// clone 复制声明及其可变切片、格式字段和限额，供每个 Session 保存独立视图。
func (d Descriptor) clone() Descriptor {
	// 1. 标准格式与组合说明复制全部可变字段。
	d.Formats = slices.Clone(d.Formats)
	for i, f := range d.Formats {
		f.SchemaJSON = slices.Clone(f.SchemaJSON)
		f.ExampleJSON = slices.Clone(f.ExampleJSON)
		f.Sources = slices.Clone(f.Sources)
		f.TextLimit = cloneLimit(f.TextLimit)
		f.ButtonLabelLimit = cloneLimit(f.ButtonLabelLimit)
		d.Formats[i] = f
	}

	d.Combinations = slices.Clone(d.Combinations)
	for i, rule := range d.Combinations {
		rule.Formats = slices.Clone(rule.Formats)
		rule.ExampleJSON = slices.Clone(rule.ExampleJSON)
		d.Combinations[i] = rule
	}

	// 2. 能力限额和权限隐含关系独立复制，类型化声明保留不可变定义。
	d.Capabilities = slices.Clone(d.Capabilities)
	for i := range d.Capabilities {
		d.Capabilities[i].TextLimit = cloneLimit(d.Capabilities[i].TextLimit)
	}
	d.Extensions = slices.Clone(d.Extensions)
	d.Permissions = slices.Clone(d.Permissions)
	for i := range d.Permissions {
		d.Permissions[i].Implies = slices.Clone(d.Permissions[i].Implies)
	}
	d.Events = slices.Clone(d.Events)
	d.Actions = slices.Clone(d.Actions)
	return d
}

// Validate 汇总平台声明的重复、名称归属、Schema 与示例错误。HTTP 路由由启动流程单独校验。
func (d *Descriptor) Validate() error {
	return convert.ValidateDescriptor(&convert.Descriptor{
		AdapterID: d.AdapterID, Formats: d.Formats, Combinations: d.Combinations,
		Capabilities: d.Capabilities, Extensions: d.Extensions, Permissions: d.Permissions,
		Events: d.Events, Actions: d.Actions,
	})
}
