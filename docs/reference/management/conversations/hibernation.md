# 插件休眠

本页说明插件与 Agent 的休眠准入、同代次唤醒、等待预算、自动空闲策略、手动休眠、重启恢复和休眠策略端点，面向部署 Core 的运维者与维护休眠流程的贡献者。
更新时机：休眠准入、唤醒预算、空闲策略、手动休眠或策略端点变化时。

SDK 侧的 `OnSleep` 回调见[生命周期回调](https://alonabot.github.io/docs/advanced/hooks#lifecycle-callbacks)，动态操作策略的持久化见[工具策略](policies.md#动态操作的持久化)。

plugin/agent 的 `sleep_capable` 缺省为 true，显式 false 要求常驻。全局 `always_on`、开发组件、Adapter、WebUI、活动引用与现有路由判断继续生效。

HTTP、Hook、Raw、Bus 订阅及持续事件路由在自动策略下返回 `route_requires_resident`；显式逐组件正时长覆盖该路由要求并返回逐路由警告，manifest 的常驻声明继续生效。

## 同代次唤醒

已安装 plugin/agent 从 SUSPENDED 按命令/事件、Service、工具与 HTTP 请求恢复原代次。Core 唯一 Waker 在 ACTIVATED、摘要核对及全部绑定后开放交付；等待期间沿用接纳时的绝对期限。

同代次 RESUME 复用配置与 DB，跳过数据库迁移回调；配置仍执行加载、补值/校正与 required 校验，完整结果须与原快照一致。开发组件沿用当前绑定与原生命周期。

### 等待预算与 HTTP 错误

`internal/shared/tune` 统一登记 `WAKE_QUEUE_REQUESTS` 与 `WAKE_QUEUE_BYTES`；等待 payload 同时占用 Core 总预算。缺省值与上下界用 `alonabot tune list` 查看，可经 `--args` 覆盖，见[调优参数](../access/tuning.md)。

HTTP 等待只占条数，正文在交付后流式读取；唤醒失败分别映射为 429（预算满）、504（期限到达）或 503（其他失败）。

## 自动空闲策略

`sleep.mode` 缺省 `component_idle`，`sleep.idle_timeout` 缺省 `15m`，`sleep.plugins` 缺省为空；覆盖接受 `never` 或正时长，删除覆盖恢复自动准入。

### 冷启动冷却

`SLEEP_MIN_UPTIME`、`SLEEP_COLD_START_WINDOW` 与 `SLEEP_COLD_START_MAX` 登记在[调优参数](../access/tuning.md)，窗口内冷启动超过上限后固定常驻一个窗口，期间启动保持原冷却截止。

## 手动休眠

`POST /api/v1/plugins/{id}/suspend` 让空闲的插件或 Agent 立即休眠，休眠策略保持不变。请求不需要正文，也不检查空闲时长、最短运行时间和冷启动冷却。

成功返回 200。组件带有常驻路由时，响应附 `warnings`，没有警告时为 `{}`。组件已经休眠时同样返回成功：

```json
{"warnings":["route http.GET.2f70616765: HTTP may cause frequent wakeups"]}
```

### 资格

组件须为已安装的 plugin 或 agent，`sleep_capable` 不为 false，且逐插件策略不是 `never`。全局 `always_on` 和常驻路由不影响资格。

[休眠策略查询](#查询和调整休眠策略)的 `suspension` 字段给出 `eligible`、`reason` 与可选的 `warnings`，外层同名字段只描述自动休眠。`suspension.reason` 可用时为空，其他取值如下：

| 取值 | 含义 |
| --- | --- |
| `manifest_requires_resident` | manifest 声明 `sleep_capable: false` |
| `in_process` | 开发组件 |
| `policy_never` | 逐插件策略为 `never` |
| `route_snapshot_unavailable` | 没有有效的已提交路由快照，例如安装后从未启用 |

`suspension` 不反映当前是否正在运行或忙碌，运行状态由 `GET /api/v1/plugins/{id}/runtime` 提供。

### 错误

组件不存在、已卸载或属于其他角色时返回 404 / `NOT_FOUND`。以下情况返回 412 / `FAILED_PRECONDITION`，`safe_message` 说明原因：

- 不符合上述资格。
- 组件未启用、未运行或尚未就绪。
- 组件仍有进行中的工作，或停止前又收到新的活动。进行中的工作不受影响，完成后可以重试。

Core 已接纳重启、停机或自更新操作时，管理服务返回 409。Core 进入停机阶段后，HTTP 入口直接返回 503。

### 唤醒与限制

休眠后按[同代次唤醒](#同代次唤醒)与[调度唤醒](#调度唤醒与期限)恢复，[应用配置](../components/config-updates.md#应用状态与结果核对)也会先唤醒组件；运行记录的休眠原因与自动休眠相同，均为 `idle`。

Hook 与 Bus 订阅不会唤醒组件：休眠期间跳过其 Hook，发布到 Bus 的事件不会补发。

重启 Core 或休眠设置发生变化时，Core 会按生效策略重新判断。仍不符合自动休眠条件的已启用组件会恢复运行。

## 调度唤醒与期限

Scheduler 自然到期唤醒，复用同一 Waker 与上述等待预算；payload 按完整 HandlerRequest 的编码字节计入。

静态 deadline 为原 scheduled_at 加 `JOB_TIMEOUT`，动态从取得并发名额开始计算，冷启动计入原期限；等待继续占用原运行槽与 `TASK_CONCURRENCY` 名额。

## 工具查询与调用

工具目录查询会读取可唤醒快照并保持组件休眠。工具调用使用同一快照完成访问、策略、参数 Schema、权限和用户确认，允许后才唤醒。派发前复核提交代次及实际路由。在线提供方始终绑定调用开始时的 Session 与声明。

## Core 重启后的恢复

Core 重启后，已启用且处于 SUSPENDED 的已安装组件先校验安装目录、清单、协议、配置 Schema、文案与已提交路由的构建和路由摘要。校验成功且当前 `core_config.json` 仍允许休眠时，恢复命令路由、本地化目录、动态操作声明及持久调度，保留原代次和 SUSPENDED 状态。

`command.List` 从快照读取静态命令，仅唤醒有动态命令通过静态筛选的组件，按组件批量查询[命令动态可用性](../../protocol/builtin-services.md#命令目录)。

组件恢复调度时，仍有处理函数的到期一次性 `at` 任务按原定时间立即入队，必要时唤醒组件。无论迟到多久，每个任务只补执行一次。`ScheduledPayload.ScheduledAt` 保留原定时间。周期任务（`interval`、`cron`）只安排未来触发。

一次性任务沿用并发限制，派发前先删除持久化记录。恢复时已到期且组件未登记对应任务名的记录会被删除，计入本次 Core 运行期间的 `TaskStats.Expired`。

若离线设为全局 `always_on` 或逐插件 `never`，下次启动按常驻策略拉起组件。校验失败记录 FAILED 与具体原因。

## 查询和调整休眠策略

休眠使用 `GET`/`PUT /api/v1/core/sleep`、`GET`/`PUT`/`DELETE /api/v1/plugins/{id}/sleep-policy` 及 `GET /api/v1/plugins/{id}/runtime`。立即休眠见[手动休眠](#手动休眠)。

逐插件 PUT 为 `{"policy":"never"}` 或正时长，DELETE 恢复自动策略；读取保持休眠。

管理 CLI 可直接查询和调整逐插件策略（复用 `--data-dir` 与 `--admin-url`）：
```fish
alonabot plugin sleep
alonabot plugin sleep my-plugin
alonabot plugin sleep my-plugin never
alonabot plugin sleep my-plugin 15m
alonabot plugin sleep my-plugin auto
```

无参数返回全局设置与全部已安装 plugin/agent 的策略和运行状态；单 ID 返回对应对象。`auto` 删除覆盖，`never` 与正时长立即写回设置并生效。全局模式与时长通过 `PUT /api/v1/core/sleep` 修改，两项必填。

管理读取保持休眠；自动准入需要路由而尚无有效已提交快照时，策略查询返回 412 / `FAILED_PRECONDITION`，全局设置与 runtime 可独立读取。保存后的恢复失败保留实际错误；重新 GET 核对已保存设置。

唤醒与调度的实现、测试入口见[架构地图](../../../agent/architecture/README.md)；开发验证见[源码开发](../../../agent/development/verification.md#验证改动)。
