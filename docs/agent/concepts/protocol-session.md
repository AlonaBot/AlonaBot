# 协议与 Session

协议定义在 [`contracts/proto/alonabot/v1`](../../../contracts/proto/alonabot/v1)，Core 和 SDK 共用 [`internal/wire`](../../../internal/wire) 实现。

当前协议为 **2.0**。Core 在安装、启动和回滚前检查进程包的协议主版本与必需能力，详情见[组件协议与升级](../../reference/management/installation.md#组件协议与升级)。握手仍核对实际声明，认证后的主版本不匹配返回 `FAILED_PRECONDITION: protocol major version mismatch`。

## 分帧

每帧是 4 字节无符号大端长度加一个 Protobuf [`Envelope`](../../../contracts/proto/alonabot/v1/envelope.proto)，Envelope 载荷上限 4 MiB，四字节长度前缀另计。Envelope 带帧种类、Session ID、调用方向与 call ID、期限、trace ID、目标、payload 及其契约 ID，以及错误信息。零长度、超限或无法解码的帧会直接让 Session 失败。

## 握手

组件启动后按固定顺序进入可用状态：

1. `HELLO`：组件出示身份与 secret，双方协商协议版本和能力。
2. `HELLO_ACK` 附带 `Bootstrap`：Core 下发代次、候选配置、数据库描述、日志级别、阶段与 Session 限额等私有输入。
3. `REGISTER`：组件完成配置准备与 `OnStart` 后，一次性提交全部路由，Core 原子校验整份注册集。
4. `PREPARED`：Core 确认持久化快照。
5. `ACTIVATE`：Core 在状态库提交唯一的 Active 代次后通知组件。
6. `ACTIVATED`：组件的 `OnReady` 成功，开始接收业务调用。

## 调用

调用按 `(Session, 发起方向, call ID)` 匹配，期限是绝对时间。插件在处理 Core 的请求时发起的子调用，用 `parent_call_id` 挂在这个仍在进行的请求之下，继承它的可信上下文，期限只能沿用或缩短。

取消是协作式的，已经发生的副作用会保留。payload 和 error 可以同时出现，用来表示「部分成功」，调用方两者都要保留。

## 为什么在启动时固定注册

注册在启动时一次性固定，权限和启用状态由 Core 在运行时动态决定，这样 Core 能在派发前就知道每个组件声明了什么。同一套帧格式同时用于 TCP、stdio 和同进程模式，SDK 不需要区分运行方式。
