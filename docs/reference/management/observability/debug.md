# 调试接口

本页说明如何调用 Adapter 的操作、注入调试事件，面向调试客户端作者与维护调试接口的贡献者。
更新时机：调试端点或请求字段变化时。

| 端点 | 作用 |
| --- | --- |
| `GET /api/v1/debug/adapters/{instance}/operations` | 列出实例声明的操作 |
| `POST /api/v1/debug/adapters/call` | [调用一个操作](#调用-adapter-操作) |
| `POST /api/v1/debug/events` | [注入一个事件](#注入事件) |

操作列表的每一项包含 `name`、`version`、`scope`、`params_schema` 和 `result_schema`。`scope` 为 `CHAT` 或 `ACCOUNT`，决定调用时怎样指定目标。

## 调用 Adapter 操作

| 操作范围 | 请求字段 |
| --- | --- |
| 会话 `CHAT` | `"to":"tg1:group:-100123#45"` |
| 账号 `ACCOUNT` | `"instance":"tg1"` |

请求另外包含操作的 `name`、`version` 和 `params`。`to` 与 `instance` 同时出现、都省略或与操作范围不符时，返回 `INVALID_ARGUMENT`。

响应包含 `trace_id` 和 `payload`，失败时在 `error` 中给出 `code`、`message` 和 `details`。标准操作的 `params` 与 `payload` 使用 ProtoJSON，包括回执中的 `Target`。

命令行与 SDK 调试客户端调用同一端点，用法见 [CLI 参考](https://alonabot.github.io/docs/reference/cli#平台账号)与[测试运行中的 Core](https://alonabot.github.io/docs/advanced/testing#测试运行中的-core)。

### 命令菜单

`sdk/command.menu` 用 `instance` 指定账号。设置某个聊天的菜单时，把位置写在 `params.menu.scope.chatId` 中，格式为 `类型:会话 ID`，不带话题。

## 注入事件

`POST /api/v1/debug/events` 接收 `{"event":<ProtoJSON>}`，把它当作平台事件交给 Core 处理。

响应的 `replies[].session` 是收到回复的会话，另外返回解码回复所需的 `adapter_id` 和 `account_id`。
