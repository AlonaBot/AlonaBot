# 进程模型

本页说明组件为什么运行在独立进程里、怎样与 Core 连接，以及 Core 信任谁，面向第一次阅读源码的开发者。
更新时机：进程隔离、连接方式、休眠、注册方式或信任边界变化时。

## 一个组件一个进程

Core 启动组件进程，完成握手，然后持续监控它。一个组件崩溃时，Core 和其他组件继续运行。

组件异常退出后，Core 自动重启它。`RESTART_WINDOW` 内异常退出达到 `RESTART_MAX_CRASHES` 次后，Core 停用这个组件。两个参数见[调优参数](../reference/management/access/tuning.md)。

Core 只重启进程，不重试中断的业务调用，因为无法知道它是否已经产生效果。

**为什么隔离**：插件可以运行任意 Go 代码。放在独立进程里，崩溃、内存泄漏和依赖版本冲突都不会扩散，也能直接看出每个组件占用多少内存。代价是跨进程通信的开销，以及一套握手和调用协议。

## 协议与 Session

组件与 Core 通过一条连接交换 Protobuf 帧。每次启动都建立新的 Session，组件用一次性的 secret 认证。

连接缺省使用 Core 监听的本机 TCP 端口，也可以使用 stdio。帧格式在 TCP、stdio 和同进程模式中相同，所以 SDK 不需要区分运行方式。

协议定义在 [`contracts/proto/alonabot/v1`](../../contracts/proto/alonabot/v1)，实现是 Core 与 SDK 共用的 [`internal/shared/wire`](../../internal/shared/wire)。握手、调用和取消的规则见[Session 与调用](../reference/protocol/session.md)，版本协商见[协议版本](../reference/protocol/versioning.md)。

### 为什么在启动时固定注册

组件在启动时一次提交全部路由，运行期间不再增减。Core 因此在分发之前就知道每个组件能处理什么。启用状态和权限由 Core 在运行时判断，修改它们不需要组件重新注册。

## 休眠

空闲的插件和 Agent 会退出进程以节省内存。有新的工作需要它们时，Core 再启动进程。休眠前后使用同一代次、配置和数据库。

需要持续接收请求或事件的组件缺省不休眠，例如注册了 Hook 或 HTTP 路由的插件。规则见[插件休眠](../reference/management/conversations/hibernation.md)，实现见[唤醒与休眠控制](../architecture/runtime/hibernation.md)。

## 同进程模式

Core 与组件也可以编进同一个 Go 程序。[`embedded`](../../embedded) 用它把机器人嵌入已有应用，[`plugintest`](../../plugintest) 用它在 `go test` 中启动真实的 Core。装配代码与独立进程模式共用 [`internal/core/app`](../../internal/core/app)。

同进程的组件没有隔离，未捕获的 panic 会结束整个程序。

## 信任边界

- **组件是受信代码。** 它与 Core 以同一个系统用户运行，能做这个用户能做的任何事。进程隔离只限制故障，不是安全沙箱，所以只安装信任的组件。
- **插件页面不受信。** Core 给插件的 HTTP 响应加上沙箱 CSP，清除其中的 Cookie，转发请求前移除管理凭据，见[插件响应头](../reference/management/access/http-entry.md#插件响应头)。
- **平台用户不受信。** 用户的身份和权限只来自 Adapter 的可信元数据与 Core 设置。
- **管理入口需要认证。** 只接受 `base_url` 主机名下的请求，见[管理认证](../reference/management/access/authentication.md)与[监听与 Host](../reference/management/access/http-entry.md#监听与-host)。
