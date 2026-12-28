# 唤醒与休眠控制

本页说明 Core 的唯一 Waker、各入口的唤醒与活动引用、调度到期唤醒、空闲控制器、手动休眠及休眠策略管理的装配，面向修改休眠、唤醒或空闲停止流程的贡献者。
更新时机：Waker 接口、活动引用、调度唤醒或空闲判定变化时。

休眠的管理契约见[插件休眠](../../../reference/management/conversations/hibernation.md)。

## Waker

每个 Core 的 runtime 通过 `WakeOptions{Store, Global, QueueRequests, QueueBytes, Start}` 创建唯一的 `supervisor.Waker` 并注入 `supervisor.Spec.Waker`。`EnsureActive(ctx context.Context, pluginID string, payloadBytes int64) (func(), error)` 合并启动、管理三种等待预算并返回活动释放函数；`Ready(running *Running)` 在 ACTIVATED、摘要核对及 Router、Bus、HTTP、Scheduler 全部绑定后开放交付。`AcquireActivity(pluginID string, session *wire.Session) (func(), error)` 只取得当前 Session 引用，幂等释放始终归属原 Session。`Running.StopIdle(t0 time.Time, lastActivityAt time.Time) host.StopResult` 在逐插件锁与 Waker 活动门禁内复核管理状态、Session、Ready、零引用与实际活动结束时刻，变化时返回 Cancelled；进入 QUIESCING 后冻结新派发，新请求等待旧树退出、SUSPENDED 与下一次 Ready。wire 的 `Options.RequestActivity func(*wire.Inbound) (func(), *pb.ErrorInfo)` 经 host.ActivateOptions、supervisor.Prepare 同步接入 Waker，与 Session 在途登记共用临界区；正常 WaitIdle 覆盖整个准入区间。

## 重载期间的命令和消息

候选切换和开发组件重启由 `Runtime.DoReload` 调用 `Waker.BeginReload` 标记。已取得活动引用的事件在旧 Session 上执行完毕，发起方在运行队列外等它们排空，旧 Handler 仍可通过队列唤醒依赖。新到的命令和消息沿用原请求期限、等待条数、载荷字节和全局预算。正式组件按已提交快照匹配，开发组件在重启期间临时保留路由。重载结束后等待者重新核对状态：失败但旧代次已恢复时由旧代次处理，组件无法运行时返回当前原因。

交付前 Router 核对当前 Session 与已提交快照的路由声明、路径命令的生效名称，再按当前权限和 Profile 复核。通过后用当前 Caller 准备媒体并绑定参数。已调用的 Handler 不重发。依赖调用和管理操作通过 `EnsureDependency` 沿用仍活跃的 Session，排空期间立即返回错误，避免重载等待自身。

## 唤醒入口与活动引用

Router 与 Broker 的 `Options.EnsureActive`、HTTP 的 `Server.SetWake(snapshot, ensure)` 共用同一唤醒入口；匹配、过滤及准入先于唤醒，完整绑定后按原绝对期限复核代次和路由。`router.WithActivity(p, acquire)` 包装实际调用与 EVENT 写出并组合原 `Request.Late`；Hook、已运行 schedule 同样经过该包装。Bus 的 `Attach(p router.Plugin, caller ...router.Caller)` 保留单参数入口，生产装配传订阅者自身 Caller，通过 `Options.AcquireActivity` 持有排队工作。媒体通过 `Store.SetActivity`、延续与等待通过 `continuation.Options.AcquireActivity` 接入；主动出站服务在生产 Handler 中持有至实际业务返回。HTTP 引用在反向代理返回时释放；HTTP/Bus 仍在执行的 SDK 回调沿用正常停止截止。

## 活动快照与冷启动记录

Waker 通过 `Activity(pluginID string) ActivityStatus` 提供 Session、Ready、References、LastActivityAt、ColdStarts 与 ColdStartSequence 的独立快照；Core 空闲控制器消费后经 `AcknowledgeColdStarts(pluginID string, through uint64)` 回收历史前缀，常驻、停用和休眠实例同样消费。控制器按窗口清理记录并保持固定冷却截止。Scheduler 到期唤醒保留原 JOB_TIMEOUT，验证入口见[源码开发](../../development/verification.md#验证改动)。

## 调度到期唤醒

`scheduler.Options.EnsureActive func(ctx context.Context, pluginID string, payloadBytes int64) (release func(), err error)` 由 app 接到同一 `slots.Controller.EnsureActive`；`func (s *Scheduler) Suspend(pluginID string)` 保留正常 IDLE 计划。静态绝对期限为原 scheduled_at 加 JOB_TIMEOUT，动态从取得并发名额、开始交付或唤醒等待时计算；等待保留运行槽与动态并发名额，按完整 HandlerRequest 编码字节占用既有唤醒预算。相同代次与路由的 resume Attach 保留计划、已接纳项、已消费 at 的待交付所有权、起点和暂停状态；清理未注册的过期 at 并更新 Expired/Unregistered、归还配额。Supervisor 独占独立进程的调度撤销与 Released，旧树退出只释放旧 Session 的实际槽；runtime 在操作队列内撤销唤醒失败的计划并保留完整错误。

## 空闲控制器

`internal/core/idle/` 提供：`Resolve(s settings.Sleep, m *manifest.Manifest, independent bool, routes []*pb.RouteDescriptor) Policy` 只读判定自动准入、原因与全路由 warnings，并在 `Policy.Suspension` 给出不受全局模式影响的手动休眠资格；`New(values tune.Values) *Controller` 与 `CanStop(pluginID string, policy Policy, runtime component.RuntimeStatus, activity supervisor.ActivityStatus, now time.Time) bool` 判定实际空闲、最短运行及固定冷却，由 runtime 操作队列每秒检查并调用 StopIdle。管理设置使用 `File.WithPublisher(publish func(change func() error) error) *File` 共享文档、快照与锁，Update/Reload 交给 runtime.Do 串行发布；有效 sleep 变化后，在循环及文件锁、插件锁外等待原代次恢复并聚合错误。

## 手动休眠

`slots.Controller.Suspend(ctx, id)` 在运行操作内核对手动休眠资格、运行状态与活动快照，再与空闲控制器共用 `stopIdle` 和 `StopIdle`。活动门禁取消停止时没有错误返回，因此停止后读取持久运行状态：唤醒须再次进入同一运行队列，本次操作返回前 SUSPENDED 不会被改写。

## 休眠策略查询与写入

`packages.Handler.SleepPolicy` 由 app 注入只读策略：复用 `idle.Resolve` 与已提交的身份匹配快照，管理层沿用原依赖方向。休眠管理端点共享管理认证，写入策略时经受管设置发布；CLI 经同一 HTTP 管理服务查询/写入。查询不启动组件，自动准入缺有效快照时返回实际 412，全局 `always_on` 下只将手动休眠标为 `route_snapshot_unavailable`；写入沿既有锁外恢复并完整返回持久化和唤醒错误。
