# 进程模型

## 一个组件一个进程

Core 启动组件进程、完成握手，并持续监控。组件崩溃不影响 Core 和其他组件。异常退出后自动重启；`RESTART_WINDOW` 内异常退出达到 `RESTART_MAX_CRASHES` 次后停用该组件，缺省值见[调优参数](../../reference/management/access/tuning.md)。Core 不自动重试业务调用。实现见 [`internal/core/supervisor`](../../../internal/core/supervisor)。

## 两种传输

缺省是 Core 持有的回环 TCP 监听，也可以用 stdio。每次启动都会创建新的 Session，并下发一次性 secret，组件凭它认证，见[认证与凭据](../../reference/protocol/session.md#认证与凭据)。

## 休眠

开启 `sleep.mode = component_idle` 后，空闲的插件会退出，在有命令、事件、服务调用、HTTP 请求或定时任务时由唯一的 Waker 原样唤醒，同一代次复用配置和数据库。

自动策略下，声明了 Hook、HTTP、Bus 订阅等常驻路由的插件不休眠；为单个插件显式设置空闲时长可以覆盖这一限制。频繁冷启动时插件会被固定常驻一段时间。准入规则见 [`internal/core/idle`](../../../internal/core/idle) 与[插件休眠](../../reference/management/conversations/hibernation.md#插件休眠)。

## 同进程模式

Core 和组件也可以编进同一个 Go 程序（库模式），装配代码与独立进程共用 [`internal/app`](../../../internal/app)。[`plugintest`](../../../plugintest) 用它在 `go test` 中启动真实 Core。同进程时组件崩溃会带走整个程序，只适合测试、调试和嵌入。

## 为什么隔离进程

插件是任意 Go 代码，进程隔离让一个插件的崩溃、内存泄漏或依赖版本冲突不扩散；按进程也能直接看出谁占了内存。代价是跨进程通信的开销，以及需要一套握手和调用协议。
