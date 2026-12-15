# 插件休眠

plugin/agent 的 `sleep_capable` 缺省为 true，显式 false 要求常驻。全局 `always_on`、开发组件、Adapter、WebUI、活动引用与现有路由判断继续生效。

HTTP、Hook、Raw、Bus 订阅及持续事件路由在自动策略下返回 `route_requires_resident`；显式逐组件正时长覆盖该路由要求并返回逐路由警告，manifest 的常驻声明继续生效。

## 同代次唤醒

已安装 plugin/agent 从 SUSPENDED 按命令/事件、Service、工具与 HTTP 请求恢复原代次。Core 唯一 Waker 在 ACTIVATED、摘要核对及全部绑定后开放交付；等待期间沿用接纳时的绝对期限。

同代次 RESUME 复用配置与 DB，跳过数据库迁移回调；配置仍执行加载、补值/校正与 required 校验，完整结果须与原快照一致。开发组件沿用当前绑定与原生命周期。

### 等待预算与 HTTP 错误

`internal/tune` 统一登记 `WAKE_QUEUE_REQUESTS=256`（≥1）与 `WAKE_QUEUE_BYTES=16MiB`（4MiB～`CORE_MAX_PAYLOAD`）；等待 payload 同时占用 Core 总预算。可经 `--args` 覆盖，名称、单位、上下界及来源错误沿用 现行指南。

HTTP 等待只占条数，正文在交付后流式读取；唤醒失败分别映射为 429（预算满）、504（期限到达）或 503（其他失败）。

## 自动空闲策略

`sleep.mode` 缺省 `always_on`，`sleep.idle_timeout` 缺省 `15m`，`sleep.plugins` 缺省为空；覆盖接受 `never` 或正时长，删除覆盖恢复自动准入。

### 冷启动冷却

`SLEEP_MIN_UPTIME=5m`（>0）、`SLEEP_COLD_START_WINDOW=1h`（>0）与 `SLEEP_COLD_START_MAX=3`（≥1）统一登记，窗口内冷启动超过上限后固定常驻一个窗口，期间启动保持原冷却截止。

## 调度唤醒与期限

Scheduler 自然到期唤醒，复用同一 Waker 与上述等待预算；payload 按完整 HandlerRequest 的编码字节计入。

静态 deadline 为原 scheduled_at 加 `JOB_TIMEOUT=15m`（>0），动态从取得并发名额开始计算，冷启动计入原期限；等待继续占用原运行槽与 `TASK_CONCURRENCY=16` 名额（≥1 且 ≤ SESSION_MAX_INFLIGHT）。

## 工具查询与调用

工具目录查询会读取可唤醒快照并保持组件休眠。工具调用使用同一快照完成访问、策略、参数 Schema、权限和用户确认，允许后才唤醒。派发前复核提交代次及实际路由。在线提供方始终绑定调用开始时的 Session 与声明。

## Core 重启后的恢复

Core 重启后，已启用且处于 SUSPENDED 的已安装组件先校验安装目录、清单、协议、配置 Schema、文案与已提交路由的构建和路由摘要。校验成功且当前 `core_config.json` 仍允许休眠时，恢复命令路由、本地化目录、动态操作声明及持久调度，保留原代次和 SUSPENDED 状态。

`command.List` 从快照读取静态命令，仅唤醒有动态命令通过静态筛选的组件，按组件批量查询[命令动态可用性](../../development/route-registration.md)。未来任务到期后按需唤醒；停机期间已过期的一次性 `at` 任务会被丢弃，周期任务只安排未来触发。

若离线修改为全局 `always_on` 或逐插件 `never`，下次启动按常驻策略拉起组件。校验失败记录 FAILED 与具体原因。

## 动态操作与策略

动态操作同步在成功响应前写入 `plugin_operation`，卸载时随安装状态事务清理。管理策略目录中的 `default` 对未声明项返回 `unknown`，`override` 的 `inherit` 表示未设置覆盖；操作策略键在休眠与恢复过程中保持一致。

## SDK 休眠回调

`p.OnSleep(func(context.Context) error)` 最多登记一次。SDK 收到原因是 `IDLE` 的 `STOPPING` 时先调用 `OnSleep`，再调用 `OnStop`，两者共用原停止期限。其他停止原因只调用 `OnStop`。回调返回的错误和 panic 原因会写入日志，随后的清理继续执行。

若回调到期仍未返回，SDK 停止等待并继续关闭 Session。唤醒时由 `OnStart` 和 `OnReady` 重新初始化，协议就绪后再次执行 `OnActivated`。

## 查询和调整休眠策略

管理 CLI 可直接查询和调整逐插件策略（复用 `--data-dir` 与 `--admin-url`）：
```fish
alonabot sleep-policy
alonabot sleep-policy my-plugin
alonabot sleep-policy my-plugin never
alonabot sleep-policy my-plugin 15m
alonabot sleep-policy my-plugin auto
```

无参数返回全局设置与全部已安装 plugin/agent 的策略和运行状态；单 ID 返回对应对象。`auto` 删除覆盖，`never` 与正时长立即写回设置并生效。全局模式与时长通过[管理 API](api.md#管理-api) 的 `PUT /api/v2/core/sleep` 修改，两项必填。

管理读取保持休眠；需要路由而尚无有效已提交快照时，策略查询返回 412 / `FAILED_PRECONDITION`，全局设置与 runtime 可独立读取。保存后的恢复失败保留实际错误；重新 GET 核对已保存设置。

唤醒与调度的实现、测试入口见[架构地图](../../architecture/README.md)；开发验证见[源码开发](../../development/verification.md#验证改动)。

## 删除 Adapter 实例

删除 Adapter 实例时，Core 同步清除它的事件游标、Profile 指定和会话访问名单条目；名单的访问模式及其他实例条目保留。同名重建使用全新游标。普通停用与重启保留这些状态。
