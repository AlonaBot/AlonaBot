# 进程模型

本页解释组件进程、传输方式、休眠与同进程模式、协议与 Session，以及插件、页面、平台用户与管理入口的信任边界及其设计原因，面向第一次阅读源码的开发者。
更新时机：进程隔离、传输、休眠准入、握手与注册方式或信任边界变化时。

## 一个组件一个进程

Core 启动组件进程、完成握手，并持续监控。组件崩溃不影响 Core 和其他组件。异常退出后自动重启；`RESTART_WINDOW` 内异常退出达到 `RESTART_MAX_CRASHES` 次后停用该组件，缺省值见[调优参数](../../reference/management/access/tuning.md)。Core 不自动重试业务调用。实现见 [`internal/core/supervisor`](../../../internal/core/supervisor)。

## 两种传输

缺省是 Core 持有的回环 TCP 监听，也可以用 stdio。每次启动都会创建新的 Session，并下发一次性 secret，组件凭它认证，见[认证与凭据](../../reference/protocol/session.md#认证与凭据)。

## 休眠

`sleep.mode` 缺省为 `component_idle`，空闲的插件会退出，在有命令、事件、服务调用、HTTP 请求或定时任务时由唯一的 Waker 原样唤醒，同一代次复用配置和数据库。

自动策略下，声明了 Hook、HTTP、Bus 订阅等常驻路由的插件不休眠；为单个插件显式设置空闲时长可以覆盖这一限制。频繁冷启动时插件会被固定常驻一段时间。准入规则见 [`internal/core/idle`](../../../internal/core/idle) 与[插件休眠](../../reference/management/conversations/hibernation.md#插件休眠)。

## 同进程模式

Core 和组件也可以编进同一个 Go 程序（库模式），装配代码与独立进程共用 [`internal/core/app`](../../../internal/core/app)。[`plugintest`](../../../plugintest) 用它在 `go test` 中启动真实 Core。同进程时组件崩溃会带走整个程序，只适合测试、调试和嵌入。

## 为什么隔离进程

插件是任意 Go 代码，进程隔离让一个插件的崩溃、内存泄漏或依赖版本冲突不扩散；按进程也能直接看出谁占了内存。代价是跨进程通信的开销，以及需要一套握手和调用协议。

## 协议与 Session

协议定义在 [`contracts/proto/alonabot/v1`](../../../contracts/proto/alonabot/v1)，Core 和 SDK 共用 [`internal/shared/wire`](../../../internal/shared/wire) 实现。

组件与 Core 在一条连接上交换长度前缀的 Protobuf 帧；组件经固定的握手与注册顺序进入可用状态，之后双方按调用编号收发带期限、可取消、可返回部分结果的调用。版本与能力协商见[协议版本](../../reference/protocol/versioning.md)，帧格式见[分帧](../../reference/protocol/session.md#分帧)，握手顺序与调用规则见[Session 与调用](../../reference/protocol/session.md)。

### 为什么在启动时固定注册

注册在启动时一次性固定，权限和启用状态由 Core 在运行时动态决定，这样 Core 能在派发前就知道每个组件声明了什么。同一套帧格式同时用于 TCP、stdio 和同进程模式，SDK 不需要区分运行方式。

## 信任边界

- **插件是受信代码**：它和 Core 以同一个系统用户运行，能做这个用户能做的任何事。进程隔离只用来限制故障，不是安全沙箱，所以只安装信任的组件。
- **插件页面不受信**：插件的 HTTP 响应被强制加上沙箱 CSP，Core 会清除插件设置的 Cookie，转发前去掉管理凭据。
- **平台用户不受信**：身份和权限只来自 Adapter 的可信元数据与 Core 设置。
- **管理入口**：管理 API 只在 `base_url` 的主机名下提供，使用管理 token、Cookie 加 CSRF；监听非回环地址时，`base_url` 必须是 https，或者配置可信反向代理。见[管理认证](../../reference/management/access/authentication.md)与[HTTP 入口与路由](../../reference/management/access/settings.md#监听与-host)。
