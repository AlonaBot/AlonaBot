# 渲染设置服务

本页说明组件读取 Core 渲染服务设置的固定服务 `core.render.settings`，面向实现渲染客户端的 SDK 维护者。
更新时机：`core.render.settings` 的载荷、门禁或调用条件变化时。

## 请求与响应

`core.render.settings` 接受已就绪组件的无载荷请求，允许沿在途父调用发起，也允许后台根调用。成功载荷使用 JSON schema ID `alonabot.render.settings.v1`、版本 1，包含 `endpoint` 与 `token` 两个字符串。请求走固定服务门禁并拒绝管理调试身份。

## 兼容与凭据

该服务沿用现有协议协商，不提供该服务的 Core 返回 `NOT_FOUND`。凭据载荷留在经过认证的组件 Session，图片和素材沿组件到渲染服务的 HTTP 传输。

管理端的设置方式见[渲染服务设置](../management/render-settings.md)，插件用法见[渲染图片](../sdk/rendering.md)。
