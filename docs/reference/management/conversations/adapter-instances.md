# Adapter 实例

本页说明 Adapter 实例的列表、创建、启停、删除与实例配置端点，以及删除实例时清理的状态，面向管理员与管理客户端作者。
更新时机：实例端点、实例状态、实例配置校正或删除清理范围变化时。

## 实例端点

实例 ID 在所有 Adapter 中唯一。Core 根据 `{id}` 查询所属平台和安装包。

- `GET /api/v1/instances` 列出实例。
- `POST /api/v1/instances` 创建实例，请求体包含 `package_id`、`instance_id`、`config` 和可选的 `confirm`。更换平台所属安装包时先查看受影响的实例，提交 `confirm: true` 会清除原配置块及默认选择。
- `POST /api/v1/instances/{id}/start` 和 `POST /api/v1/instances/{id}/stop` 启停实例，`DELETE /api/v1/instances/{id}` 删除实例。这三种请求通过路径指定实例，无需请求体。
- 列表的 `package_state` 为所属 Adapter 组件的 `enabled`、`disabled` 或 `not_installed`（未安装或已卸载，实例配置保留）。
- 列表的 `state` 为 `running`、`reconnecting`、`failed` 或 `stopped`。`safe_error` 说明重连或失败的原因，其余状态为空。
- `reconnecting` 有两种情况，都可以停用：账号启动时连不上平台，或运行中的账号正在恢复平台连接。后一种需要 Adapter 调用 `ReportConnection`。
- 启动时 Adapter 返回 `UNAVAILABLE` 或超时，Core 会在后台继续启动账号，间隔从 1 秒逐次加倍到 30 秒，创建与启动返回 200。其他错误使账号变为 `failed`，不再重试。

## 实例配置

- `GET /api/v1/adapters/{adapter_id}/instance-schema`
- `GET /api/v1/instances/{id}` 读取配置，密钥字段已遮盖。
- `PUT /api/v1/instances/{id}` 接收 `{"config":{}}`，保留省略的密钥，将配置和安装包归属一次保存。实例不存在时返回 404。同一 Adapter 的其他实例有配置问题时仍可保存。保存不会解除本次运行中的停用。
- `GET /api/v1/instances/{id}/options?path=字段路径&q=关键词` 查询选项，`POST /api/v1/instances/{id}/options/resolve` 接收 `{"path":"字段路径","values":["值"]}` 解析选项。
- `POST /api/v1/instances/{id}/secrets/{path}/reveal` 按[查看已保存的秘密](../access/secrets.md)读取原值。

代码声明的实例允许查看配置，禁止通过管理接口编辑、清理、查看密钥原值、启停或删除。

Adapter 实例的 GET 响应也带 `corrections` 与 `unknown`，`POST /api/v1/instances/{id}/prune` 只删除该实例的无效键，保留其他值与 `${...}` 原文；实例校正与 required 检查独立进行，失败实例保留可修订的配置，其余实例继续启动。

## 删除实例

停止失败时保留实例配置。删除 Adapter 实例时，Core 同步清除它的事件游标、Profile 指定和会话访问名单条目；名单的访问模式及其他实例条目保留。同名重建使用全新游标。普通停用与重启保留这些状态。
