# 在共享包定义平台功能

本页说明插件与 Adapter 共同引用的扩展格式、事件、动作和权限定义，以及绑定、编码与调用方式，面向定义平台功能的组件作者。
更新时机：`message.ExtensionFormat`、`event.Event`、`action.Action`、`permission.Platform` 的接口或语义变化时。

## 定义示例

插件与 Adapter 可共同引用同一份类型化定义，名称和版本集中维护：

```go
package sampleapi

import (
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/action"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"github.com/AlonaBot/AlonaBot/sdk/permission"
)

// FacePayload 保存平台表情标识。
type FacePayload struct {
	ID int `json:"id"`
}

// PokePayload 保存被互动的平台用户。
type PokePayload struct {
	UserID string `json:"user_id"`
}

// MuteParams 指定平台用户及禁言状态。
type MuteParams struct {
	UserID string `json:"user_id"`
	Muted  bool   `json:"muted"`
}

// MuteResult 保存平台返回的禁言状态。
type MuteResult struct {
	Muted bool `json:"muted"`
}

// Face 绑定共享表情格式及其展示示例。
var Face = message.ExtensionFormat[FacePayload]("sample.face", 1).
	Describe("Platform face by ID", FacePayload{ID: 1})

// Poke 绑定共享互动事件。
var Poke = event.Event[PokePayload]("sample.poke", 1)

// SetMute 绑定会话范围的禁言动作。
var SetMute = action.Action[MuteParams, MuteResult]("sample.set_mute", 1, action.ScopeChat)

// Mute 声明平台禁言权限及其隐含权限。
var Mute = permission.Platform("sample.mute").Implies(permission.ChatAdmin)
```

## 绑定共享定义

Adapter 在 `Registry[I]` 中绑定共享定义与 `Instance` 的实现方法，说明、示例和 Schema 随同身份冻结注册。下例的 `platform` 实现 `adapter.Adapter[*Instance]`，`Instance` 实现账号生命周期及以下方法：

- `SendFace(context.Context, string, sampleapi.FacePayload) (*message.SendResult, *errcode.Error)`
- `SetMute(context.Context, string, sampleapi.MuteParams) (*adapter.ActionResult[sampleapi.MuteResult], *errcode.Error)`

```go
package sampleadapter

import (
	"example.com/sample/sampleapi"
	"github.com/AlonaBot/AlonaBot/sdk/adapter"
)

// Registry 将同一份共享定义绑定到账号实例的方法。
func (*platform) Registry() *adapter.Registry[*Instance] {
	return adapter.NewRegistry[*Instance]("sample").
		Messages(adapter.Handle(sampleapi.Face, (*Instance).SendFace)).
		Events(sampleapi.Poke).
		Actions(adapter.HandleAction(sampleapi.SetMute, (*Instance).SetMute)).
		Permissions(sampleapi.Mute)
}

```

插件发送引用同一个 `sampleapi.Face`：

```go
package sampleplugin

import (
	"example.com/sample/sampleapi"
	"github.com/AlonaBot/AlonaBot/sdk"
)

// sendFace 使用与 Adapter 注册相同的扩展定义发送。
func sendFace(c *sdk.EventContext) error {
	_, err := c.Send(sampleapi.Face.Segment(sampleapi.FacePayload{ID: 1}))
	return err
}
```

## 扩展描述与示例快照

扩展通过 `Key` 返回名称与版本，通过 `Describe` 立即编码并保存类型化示例的 JSON 快照与原始错误，`Descriptor` 返回载荷 Schema、元数据及独立的示例字节，`Decode` 核对片段身份后读取载荷。示例中 slice、map、pointer 的后续修改，以及对返回示例字节的修改，都保持定义中的快照不变；再次调用 `Describe` 会替换该副本的快照与错误。

标准格式可通过 `message.StandardText.Key()` 等常量获取版本身份。

## 事件与权限定义

事件定义通过 `Declaration` 注册、`New(base, payload)` 构造、`Decode` 按名称及版本解码。权限定义通过 `LabelKey` 设置文案键、`Declaration` 导出声明、`Permission` 和 `Names` 提供插件权限检查入口。

## 动作定义

动作定义提供 `Declaration`、`EncodeParams`、`DecodeParams` 和 `EncodeResult`。范围使用 `action.ScopeChat` 或 `action.ScopeAccount`。

`Call` 保留完整的 `Result.Raw` 和调用返回的安全错误，解码后的值存入 `Result.Value`；解码失败时仍返回原文，并附带解码错误。`action.Value` 构造类型化结果。

通过 `adapter.HandleAction` 绑定的方法返回 `adapter.ActionResult`；有平台 JSON 时填 `Raw`，其余情况填 `Value` 由绑定入口编码。

## 动作目标

平台动作的目标可以是 SID 或实例名，空串按动作声明选当前会话或账号。账号动作用实例名作目标。没有当前账号的后台账号动作可使用 `default_instance`。

扩展资源字段的标注见[原生扩展资源](../message/extension-resources.md)，Adapter 注册表的冻结与错误见[注册 Adapter 实现](adapter-registry.md)。
