# 查看已保存的秘密

本页说明管理客户端如何读取和编辑已保存的秘密，面向管理客户端作者和 Core 贡献者。
更新时机：秘密的读取权限、端点、路径写法或保存规则变化时。

常规配置响应只用 `{"$secret_set":true}` 表示已设置。WebUI 打开编辑表单时，按已设置的字段逐个读取原值。输入框默认隐藏原值，每行单独控制显示。隐藏只影响显示，原值已进入浏览器。

## 读取端点

| 位置 | 方法与路径 |
| --- | --- |
| 组件配置，包括官方 Agent 的模型提供商 | `POST /api/v1/secrets/{plugin}/{path}/reveal` |
| Adapter 实例配置 | `POST /api/v1/instances/{id}/secrets/{path}/reveal` |
| GitHub 令牌 | `POST /api/v1/core/github/token/reveal` |
| 渲染服务令牌 | `POST /api/v1/core/render/token/reveal` |

请求使用[管理认证](authentication.md#请求认证)。浏览器沿用登录 Cookie，携带与 `base_url` 一致的 `Origin` 和 `X-Alonabot-CSRF`。请求体留空或发送 `{}`，无需再次提交管理令牌。

成功时返回 `{"value":"…"}`，响应带 `Cache-Control: no-store`。每次成功读取都写入一条 Core 日志，只记录位置。宿主代码提供的组件和实例配置禁止读取原值。

## 定位字段

- 组件优先读取 Pending，没有 Pending 时读取 Active。命名方案只覆盖非秘密字段，读取秘密时使用组件 ID，无需指定方案。
- `path` 使用保存时的 JSON 路径，各段以点连接。键内的 `~` 和 `.` 分别写成 `~0` 和 `~1`。每层数组都使用从 0 开始的下标，模板还要包含模板键。例如 `providers.1.model.keys.0.token` 指向第二个提供商的 `model` 模板下第一行的 `token`。
- 实例配置、GitHub 令牌和渲染令牌返回设置文件中的原文，保留 `${NAME}` 引用。

## 保存表单

省略秘密字段时沿用原值，显式提交 `null` 清除。读取失败时保留原字段，避免将加载失败当成清除操作。保存时不要回传状态标记或秘密引用。

列表按位置保留原值。调整行顺序或删除中间行时，按新位置提交移位行的秘密值，空值显式清除。更换模板时不继承旧模板的秘密。各表单的写入规则见[组件配置](../components/config-updates.md#秘密字段)、[实例配置](../conversations/adapter-instances.md#实例配置)、[渲染设置](render.md#读取与修改设置)和 [GitHub 设置](../components/mirrors.md)。
