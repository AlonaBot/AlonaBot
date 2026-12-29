# 日志

本页说明控制台与日志文件的格式、日志级别、日志端点、消息摘要和启动日志，面向排查运行问题的运维者与维护日志代码的贡献者。
更新时机：日志格式、摘要规则或日志端点变化时。

日志正文的写法见[日志正文](../../../standards/logging-output.md#日志正文)，一次调用的完整步骤见[调用追踪](traces.md)。

## 控制台与日志文件

控制台给人阅读，日志文件给程序和历史查询使用，两者格式独立。

| 输出 | 内容 |
| --- | --- |
| 控制台 | 时间、来源、级别和一行摘要；WARN 及以上附源码位置，有关联调用时附 Trace |
| 日志文件 | `<data_dir>/logs/alonabot-<日期>.log`，每行一条 JSON：`time`、`level`、`source`、`message`、`attrs`、`trace_id`、`span_id`、`record_id` |
| `--log-format=json` | stderr 改为输出完整的结构化记录 |

- **错误只显示一次**：摘要末尾已经包含错误原文时，控制台不再重复附加。
- **查看完整信息**：结构化字段、源码位置和错误原文从日志文件或[日志端点](#日志端点)读取。
- **旧日志仍可查询**：历史查询同时读取早期的文本记录和现在的 JSON 记录，来源、级别与 Trace 筛选对两者都有效。

### 各级别记录什么

- **INFO**：接入、处理、发送、休眠和唤醒的结果摘要。
- **DEBUG**：内部事务与中间状态。

消息文字是否出现在摘要中由[正文开关](#正文开关)决定。模型输入输出与工具参数保存在[执行记录](executions.md)，由[采集开关](executions.md#采集开关)决定。

### 查看账号接入状态

搜索 `平台/实例名`，可以看到账号 ID，以及平台返回的显示名和用户名。实例等待反向连接时，启动记录会写明等待原因，连接成功后再记录一条 `connected`。

## 日志级别

级别从低到高为 `debug`、`info`、`warn`、`error`、`critical`。单个来源还可以设为 `off`（不输出）或 `inherit`（跟随全局）。

| 目的 | 命令 |
| --- | --- |
| 只看严重故障 | `alonabot logs --level critical` |
| 只调整本次启动的全局级别 | `alonabot run --log-level critical` |
| 保存全局级别 | `alonabot logs level global critical` |
| 保存某个组件的级别 | `alonabot logs level <组件 ID> critical` |

## 日志端点

| 方法与路径 | 用途 |
| --- | --- |
| `GET /api/v1/logs/recent` | 近期日志 |
| `GET /api/v1/logs/stream` | 实时日志（SSE） |
| `GET /api/v1/logs/history` | 按日期读取日志文件 |
| `GET`/`PUT /api/v1/logs/levels` | 读取或部分更新级别：`{"global":"info","sources":{}}` |
| `GET`/`PUT /api/v1/logs/message-content` | 读写[正文开关](#正文开关) |

前三个端点都可以用 `source`、`level`、`trace` 筛选，`level` 表示最低级别。

### 历史查询的日期

日期格式为 `YYYY-MM-DD`，按 Core 本机时区计算。

- 查询一天：`?date=2026-12-20`。
- 查询多天：`?from=2026-12-20&to=2026-12-22`，包含首尾两天，按记录时间升序返回，没有日志的日期直接跳过。

以下情况返回 400：同时使用 `date` 和范围、只给出 `from` 或 `to`、日期格式错误、`from` 晚于 `to`。

## 消息摘要

收到和发出的每条消息各生成一行摘要，来源标签为 `Adpt:<adapter_id>/<instance_id>`。

| 场景 | 摘要 |
| --- | --- |
| 收到私聊 | `private Alice(111) → hello` |
| 收到群聊 | `group 测试群(7890) · Alice(111) → hello` |
| 话题内的消息 | 会话之后附 `thread <ID>` |
| 发送成功 | 以 `←` 连接会话与内容，标明调用插件和回执中的消息 ID |
| 发送失败 | 级别为 WARN，附失败原因 |

- **群名**取事件携带的显示名，没有时读取会话目录，仍没有时只显示 ID。
- **其他事件**：编辑、撤回、成员进出、回应和按钮点击也各生成一行。
- **按钮点击**：解析成功后显示所在会话、插件、动作和路由 ID；平台提供原消息 ID 时一并显示。
- **工具确认**：单独记录一条，写明工具最终被允许还是拒绝。
- **`onebot11.notice`**：通用通知的摘要为 DEBUG，事件照常派发。

### 正文开关

`core_config.json` 的 `log.message_content` 决定摘要是否包含消息文字，默认为 `true`。

`GET /api/v1/logs/message-content` 返回 `{"message_content":true}`。`PUT` 提交同样的对象，保存后立即生效，无需重启；缺少字段、`null` 或非布尔值返回 400。

| 开关 | 文字与 Markdown | 按钮 |
| --- | --- | --- |
| 开启 | 整条摘要最多显示 80 个字符（rune），超出以 `…` 结尾 | `[buttons×2 订阅 设置]`，标签计入 80 个字符 |
| 关闭 | `[text 23 chars]`，数字为原文字符数 | `[buttons×2]` |

换行显示为 `⏎`，其他控制字符去除。

### 媒体与链接的显示

无论开关状态，以下内容都只显示占位：

- URL 和 data URL：`[url]`
- 媒体：`[image]`、`[voice 3s]`、`[video]`、`[file name.pdf]`
- 其他消息段：`[reply]`、`[@name]`、`[forward×2]`、`[extension telegram.html]`

摘要始终不包含媒体来源、base64、引用快照、扩展载荷，以及按钮的地址、回调值和令牌。

## 启动日志

| 时机 | 记录 |
| --- | --- |
| 首次生成管理令牌 | 数据目录和令牌文件的完整路径 |
| 每次启动 | 管理地址与监听地址 |
| 组件启动完成 | `Component alonabot-agent-official started (v0.4.0, PID 84820)` |

组件的各种启动路径都只记录这一条 INFO，代次和启动方式写在结构化字段中，状态转换为 DEBUG。

## SQLite 查询日志

SDK 管理的 SQLite 数据库会记录慢查询和失败的查询：

- **慢查询**：耗时超过 200ms 时记录，摘要写明耗时、阈值和可用的行数。
- **失败查询**：摘要写明耗时和错误。

两者的参数化 SQL 都在 `attrs.trace` 中，绑定值以占位符代替。
