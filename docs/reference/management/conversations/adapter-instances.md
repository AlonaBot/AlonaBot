# Adapter 实例

本页说明 Adapter 实例的列表、创建、启停、删除与实例配置端点，以及删除实例时清理的状态，面向管理员与管理客户端作者。
更新时机：实例端点、实例状态、实例配置校正或删除清理范围变化时。

## 实例端点

- `GET /api/v2/adapter/instances`
- `POST /api/v2/adapter/instances/{create,start,stop,delete}`
- create 用 `package_id`、`instance_id`、`config`、可选 `confirm`，其余用 `instance_id`
- 列表的 `package_state` 为所属 Adapter 组件的 `enabled`、`disabled` 或 `not_installed`（未安装或已卸载，实例配置保留）。
- 列表的 `state` 为 `running`、`reconnecting`、`failed` 或 `stopped`。`safe_error` 说明重连或失败的原因，其余状态为空。
- `reconnecting` 有两种情况，都可以停用：账号启动时连不上平台，或运行中的账号正在恢复平台连接。后一种需要 Adapter 调用 `ReportConnection`。
- 启动时 Adapter 返回 `UNAVAILABLE` 或超时，Core 会在后台继续启动账号，间隔从 1 秒逐次加倍到 30 秒，create 与 start 返回 200。其他错误使账号变为 `failed`，不再重试。

## 实例配置

- `GET /api/v2/adapters/{adapter_id}/instance-schema`
- `GET`/`PUT`/`DELETE /api/v2/adapters/{adapter_id}/instances/{instance_id}`
- PUT 为 `{"config":{}}`

Adapter 实例的 GET 响应也带 `corrections` 与 `unknown`，`POST /api/v2/adapters/{adapter_id}/instances/{instance_id}/prune` 只删除该实例的无效键，保留其他值与 `${...}` 原文；实例校正与 required 检查独立进行，失败实例保留可修订的配置，其余实例继续启动。

## 删除实例

删除 Adapter 实例时，Core 同步清除它的事件游标、Profile 指定和会话访问名单条目；名单的访问模式及其他实例条目保留。同名重建使用全新游标。普通停用与重启保留这些状态。
