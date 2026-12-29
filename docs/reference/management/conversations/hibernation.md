# 插件休眠

本页说明哪些插件与 Agent 可以休眠、什么会唤醒它们，以及休眠策略、手动休眠与唤醒的管理端点，面向部署 Core 的运维者与管理客户端作者。
更新时机：休眠资格、唤醒规则、休眠策略或相关端点变化时。

空闲的插件与 Agent 可以停止进程以节省内存，收到新的工作时再由 Core 唤醒。休眠不改变代次、配置和数据。

实现方式见[唤醒与休眠控制](../../../architecture/runtime/hibernation.md)，SDK 的 `OnSleep` 回调见[生命周期回调](https://alonabot.github.io/docs/advanced/hooks#lifecycle-callbacks)。

## 自动休眠

`core_config.json` 的 `sleep` 决定自动休眠：

| 设置 | 缺省值 | 说明 |
| --- | --- | --- |
| `mode` | `component_idle` | `always_on` 关闭所有组件的自动休眠 |
| `idle_timeout` | `15m` | 空闲多久后休眠 |
| `plugins` | 空 | 逐组件策略：`never` 或一个正时长 |

### 哪些组件不会自动休眠

以下组件始终常驻：

- Adapter、WebUI 和开发组件。
- `plugin.yaml` 中声明 `sleep_capable: false` 的组件。省略时为 `true`。
- 逐组件策略为 `never` 的组件。
- 仍有工作在进行的组件，直到工作结束。

带有以下路由的组件缺省也常驻，因为它们需要持续接收请求或事件：HTTP、Hook、Bus 订阅、Raw 命令，以及没有筛选条件的消息事件和其他持续事件。为这样的组件单独设置一个时长，可以让它休眠，策略查询会对每个路由给出警告。

### 冷启动冷却

组件启动后至少运行 `SLEEP_MIN_UPTIME` 才会休眠。在 `SLEEP_COLD_START_WINDOW` 内冷启动超过 `SLEEP_COLD_START_MAX` 次后，组件固定常驻一个窗口，期间再次启动不会延长冷却。

这些参数见[调优参数](../access/tuning.md)。

## 查询和调整休眠策略

| 端点 | 作用 |
| --- | --- |
| `GET /api/v1/core/sleep` | 读取全局设置 |
| `PUT /api/v1/core/sleep` | 修改全局设置，`mode` 与 `idle_timeout` 都必填 |
| `GET /api/v1/plugins/{id}/sleep-policy` | 读取组件的策略与资格 |
| `PUT /api/v1/plugins/{id}/sleep-policy` | 设置逐组件策略，`{"policy":"never"}` 或正时长 |
| `DELETE /api/v1/plugins/{id}/sleep-policy` | 删除逐组件策略，恢复自动判断 |
| `GET /api/v1/plugins/{id}/runtime` | 读取运行状态与最近一次休眠、唤醒的原因 |
| `POST /api/v1/plugins/{id}/suspend` | [立即休眠](#手动休眠) |
| `POST /api/v1/plugins/{id}/wake` | [立即唤醒](#手动唤醒) |

读取不会唤醒组件。

- 逐组件策略修改后立即生效。Core 按新设置重新判断，唤醒不再符合休眠条件的已启用组件。
- 保存成功但唤醒失败时返回实际错误，重新读取可以核对已保存的设置。
- 组件没有已提交的路由快照时，策略查询返回 412，全局设置与运行状态仍可读取。

### 策略响应

| 字段 | 说明 |
| --- | --- |
| `policy` | 逐组件策略，没有设置时为 `null` |
| `effective_policy` | 实际生效的策略 |
| `sleep_capable` | 组件是否声明支持休眠 |
| `eligible`、`reason`、`warnings` | 能否**自动**休眠、原因与警告 |
| `suspension` | 能否**手动**休眠，包含同名的三个字段 |

不能休眠时，`reason` 为以下取值：

| 取值 | 含义 | 影响手动休眠 |
| --- | --- | --- |
| `always_on` | 全局关闭了自动休眠 | 否 |
| `route_requires_resident` | 有需要常驻的路由 | 否 |
| `manifest_requires_resident` | 声明了 `sleep_capable: false` | 是 |
| `development` | 独立进程的开发组件 | 是 |
| `in_process` | 与宿主同进程运行的组件 | 是 |
| `policy_never` | 逐组件策略为 `never` | 是 |
| `route_snapshot_unavailable` | 没有已提交的路由快照，例如安装后从未启用。只出现在 `suspension` 中 | 是 |

资格不反映组件此刻是否忙碌，运行状态由 `/runtime` 提供。

### 命令行

命令行使用相同的端点，`auto` 删除逐组件策略：

```fish
alonabot plugin sleep
alonabot plugin sleep my-plugin
alonabot plugin sleep my-plugin never
alonabot plugin sleep my-plugin 15m
alonabot plugin sleep my-plugin auto
```

不带参数时返回全局设置与全部插件、Agent 的策略和运行状态。

## 手动休眠

`POST /api/v1/plugins/{id}/suspend` 让空闲的组件立即休眠，不需要请求体，也不改变休眠策略。它不检查空闲时长、最短运行时间和冷启动冷却。

成功返回 200，组件已经休眠时也返回成功。带有常驻路由的组件会附上警告，没有警告时为 `{}`：

```json
{"warnings":["route http.GET.2f70616765: HTTP may cause frequent wakeups"]}
```

| 响应 | 原因 |
| --- | --- |
| 404 / `NOT_FOUND` | 组件不存在、已卸载，或不是插件与 Agent |
| 412 / `FAILED_PRECONDITION` | 不符合资格、未启用、未就绪，或仍有工作在进行。进行中的工作不受影响，完成后可以重试 |
| 409 | Core 已受理重启、停机或自更新 |
| 503 | Core 正在停机 |

## 手动唤醒

`POST /api/v1/plugins/{id}/wake` 唤醒休眠的组件，等它可以接收工作后返回。组件已经在运行时直接返回成功，未启用或处于其他状态时返回 412。

## 同代次唤醒

休眠的组件收到命令或事件、Service 调用、工具调用、HTTP 请求或到期的定时任务时，Core 自动唤醒它。Core 先完成匹配、策略与权限检查，允许后才唤醒，因此被拒绝的请求不会启动进程。

- **代次不变**：唤醒恢复原来的代次，沿用配置与数据库，不执行数据库迁移回调。配置仍会重新加载和校正，结果必须与原来的快照一致。
- **期限不变**：等待唤醒的时间计入请求原来的期限。
- **不会唤醒的情况**：Hook 与 Bus 订阅。休眠期间跳过组件的 Hook，发布到 Bus 的事件不会补发。
- **应用配置**时会[先唤醒组件](../components/config-updates.md#组件不在运行时)。

查询工具目录使用快照，不唤醒组件。`command.List` 从快照读取静态命令，只唤醒需要判断[动态可用性](../../protocol/builtin-services.md#命令目录)的组件。

### 等待预算与 HTTP 错误

等待唤醒的请求受 `WAKE_QUEUE_REQUESTS`（条数）与 `WAKE_QUEUE_BYTES`（字节数）限制，载荷同时计入 Core 的总预算。HTTP 请求只占条数，正文在唤醒后才读取。

| HTTP 状态码 | 原因 |
| --- | --- |
| 429 | 等待预算已满 |
| 504 | 到达请求期限 |
| 503 | 其他唤醒失败 |

缺省值与范围用 `alonabot tune list` 查看，见[调优参数](../access/tuning.md)。

## 调度唤醒与期限

定时任务到期时唤醒组件，使用同样的等待预算。冷启动时间计入 `JOB_TIMEOUT`：

- 静态任务从原定触发时间开始计时。
- 动态任务从取得并发名额开始计时，等待期间继续占用运行槽与 `TASK_CONCURRENCY` 名额。

## Core 重启后的恢复

Core 重启后，已启用的休眠组件保持休眠，并恢复它的命令路由、本地化内容、动态操作声明和定时任务。恢复前会校验安装目录、清单、协议、配置 Schema 和路由快照。校验失败时，组件状态记为 `FAILED` 并保存具体原因。

设置已改为 `always_on` 或 `never` 时，组件按常驻策略启动。

### 错过的定时任务

- **一次性任务**（`at`）：到期后立即补执行一次，必要时唤醒组件。`ScheduledPayload.ScheduledAt` 保留原定时间。派发前先删除持久化记录，因此无论迟到多久都只执行一次。
- **周期任务**（`interval`、`cron`）：只安排以后的触发，不补执行。
- **没有处理函数的任务**：组件没有登记对应的任务名时，删除已到期的记录，并计入 `TaskStats.Expired`。
