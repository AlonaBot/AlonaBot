# Adapter 实例

本页说明 Adapter 实例的创建、启停、配置与删除，以及插件能访问哪些实例，面向管理员与管理客户端作者。
更新时机：实例端点、实例状态、实例配置规则或删除清理范围变化时。

一个实例对应一个平台账号。实例 ID 在所有 Adapter 中唯一，Core 根据它查出所属平台和组件。

## 实例端点

| 端点 | 作用 |
| --- | --- |
| `GET /api/v1/instances` | [列出实例](#实例状态) |
| `POST /api/v1/instances` | [创建实例](#创建实例) |
| `POST /api/v1/instances/{id}/start` | 启动，无请求体 |
| `POST /api/v1/instances/{id}/stop` | 停用，无请求体 |
| `DELETE /api/v1/instances/{id}` | [删除实例](#删除实例)，无请求体 |
| `GET /api/v1/instances/{id}`、`PUT /api/v1/instances/{id}` | [读取与保存配置](#实例配置) |
| `POST /api/v1/instances/{id}/prune` | 清理配置中无效的键 |
| `GET /api/v1/adapters/{adapter_id}/instance-schema` | 读取实例配置的表单声明 |

- **启动**要求 Adapter 组件正在运行。配置有问题时返回 412，并在列表中显示原因。
- **停用**只对本次 Core 运行有效，配置保留。重连中和启动失败的实例也可以停用。

由库模式的宿主用代码声明的实例只能查看，不能编辑、清理、查看秘密原值、启停或删除。

## 实例状态

列表的每一项包含：

| 字段 | 说明 |
| --- | --- |
| `instance_id`、`adapter_id`、`package_id` | 实例、平台与所属组件 |
| `package_state` | 所属组件的状态：`enabled`、`disabled` 或 `not_installed`。最后一种包括未安装和已卸载，实例配置仍保留 |
| `state` | `running`、`reconnecting`、`failed` 或 `stopped` |
| `safe_error` | 重连或失败的原因，其他状态为空 |
| `default` | 是否为该平台的缺省实例 |

`reconnecting` 有两种情况：

- 启动时连不上平台。Adapter 返回 `UNAVAILABLE` 或超时后，Core 在后台继续启动，间隔从 1 秒逐次加倍到 30 秒，创建与启动请求照常返回 200。其他错误使实例变为 `failed`，不再重试。
- 运行中正在恢复平台连接。这种状态需要 Adapter 调用 `ReportConnection` 上报。

## 创建实例

`POST /api/v1/instances` 的请求体包含 `package_id`、`instance_id`、`config` 和可选的 `confirm`。

- 实例 ID 已存在时返回 409。
- Adapter 处于停用状态时，创建实例会启用它。
- 同一平台换用另一个 Adapter 组件时，先返回 409 与受影响的实例。带 `confirm: true` 重试会清除原来的实例配置与缺省实例，命令行用 `--yes` 确认。

## 实例配置

- **读取**：`GET /api/v1/instances/{id}` 返回 `config`、`corrections` 和 `unknown`，秘密字段已遮盖。
- **保存**：`PUT /api/v1/instances/{id}` 接收 `{"config":{}}`。省略的秘密保留原值，实例不存在时返回 404。同一 Adapter 的其他实例有配置问题时，仍可以保存。
- **生效**：保存不会重启实例，也不会解除停用，需要重新启动实例。
- **清理**：`prune` 只删除该实例中没有声明的键，保留其他值与 `${...}` 原文。
- **候选项**：查询方式见[字段候选项](../components/config-updates.md#字段候选项)。
- **秘密原值**：`POST /api/v1/instances/{id}/secrets/{path}/reveal`，规则见[查看已保存的秘密](../access/secrets.md)。

每个实例的配置单独校正和检查必填项。一个实例失败时保留它的配置供修改，其他实例继续启动。

## 删除实例

删除会先停止实例，停止失败时保留配置。删除后，Core 同时清除它的事件游标、配置文件指派和会话访问名单中的条目，名单的模式与其他实例的条目不变。

用同一个 ID 重新创建的实例使用全新的游标。普通的停用与重启不清除这些状态。

## 插件可访问的实例

`GET`/`PUT /api/v1/plugins/{id}/allowed-instances` 读写插件可以访问的实例：

```json
{"all": false, "instances": ["tg1"]}
```

- 缺省为 `{"all":true,"instances":[]}`，允许访问全部实例。
- 限制作用于插件主动发送的消息、平台动作、实例发现和命令菜单。
- 处理事件时，在原会话回复、对触发事件的实例执行平台动作不受限制。

## 命令行

```fish
alonabot adapter instance list
alonabot adapter instance create alonabot-adapter-telegram tg1 --config ./tg1.json
alonabot adapter instance start tg1
alonabot adapter instance stop tg1
alonabot adapter instance delete tg1
```
