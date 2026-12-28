# Session 与调用

本页说明 TCP 与 stdio 传输上的帧格式，以及组件 Session 的认证与凭据、激活顺序、调用匹配与取消规则和各阶段预算，面向实现 SDK、排查协议传输与会话生命周期的维护者与组件作者。
更新时机：帧格式、长度上限、`FrameKind`、Session 认证、激活阶段、调用规则或阶段预算变化时。

当前消息类型与字段号由 [contracts/proto/alonabot/v1](../../../contracts/proto/alonabot/v1) 定义，[wire 运行时](../../../internal/shared/wire) 实现分帧与 Session 调用。

## 分帧

### 帧格式

TCP 与 stdio 均使用四字节无符号大端长度，后接 Protobuf Envelope。长度不含前缀，须为 1～4,194,304 字节，即帧上限固定为 4 MiB。零长度、超限、截断或无法解码的帧使 Session 失败，读取端不猜测下一帧边界。每条连接只有一个 writer。Core 持有回环 TCP listener（`127.0.0.1:0`）直到结束。

### 保留的帧编号

已删除的 `Heartbeat` 帧（`FRAME_KIND_HEARTBEAT`）的编号与名称在 `FrameKind` 中保留为 reserved，见 [envelope.proto](../../../contracts/proto/alonabot/v1/envelope.proto)。

## 认证与凭据

每次启动组件创建新 Session 与 32 字节 secret；认证恒时核对 secret，并核对身份、digest 和协议版本。stdio 的 stdin/stdout 传输协议帧，stderr 输出日志。Bootstrap 中的秘密、配置、数据库及 HTTP 凭据须留在日志之外。

## 激活顺序

激活顺序为 HELLO → HELLO_ACK/Bootstrap → REGISTER → PREPARED → ACTIVATE → OnReady → ACTIVATED，激活后才开始普通业务调用：

1. `HELLO`：组件出示身份与 secret，双方协商协议版本和能力。
2. `HELLO_ACK` 附带 `Bootstrap`：Core 下发代次、候选配置、数据库描述、日志级别、阶段与 Session 限额等私有输入。
3. `REGISTER`：组件完成配置准备与 `OnStart` 后一次性提交全部路由，Core 原子校验整份注册集。
4. `PREPARED`：Core 接受注册并形成待持久化快照，确认帧的载荷为空。
5. `ACTIVATE`：Core 在状态库提交唯一的 Active 代次后通知组件。
6. `ACTIVATED`：组件的 `OnReady` 成功，开始接收业务调用。

SDK 在 ACTIVATED 之后异步执行 `OnActivated`，见[生命周期回调](https://alonabot.github.io/docs/advanced/hooks#lifecycle-callbacks)。

## 调用与取消

调用按 `(session_id, initiator_side, call_id)` 匹配。call ID 非零、按方向单调递增，在同一 Session 内不复用。子调用用 `parent_call_id` 挂在父调用之下并继承其可信上下文，父调用须为同一 Session 中仍在途的 Core 发起调用。deadline 为绝对 UTC 毫秒，子调用沿用或缩短父期限。取消为协作式，已完成的副作用保留。

载荷与 ErrorInfo 可同时存在以表示部分结果，调用方须保留两者。请求缺省超时为 `REQUEST_TIMEOUT`。发送含图片、视频、语音、文件、合并转发或扩展片段的消息时，SDK 使用调用方 Context 的期限，Core 将其传给适配器；Context 没有期限时仍用缺省值。Session 失败时，挂起调用取得真实错误；认证无效时关闭连接，避免暴露凭据。

## 阶段预算

阶段预算缺省为 `PHASE_HELLO` 10s、`PHASE_CONFIG` 60s、`PHASE_MIGRATION` 15m、`PHASE_ONSTART` 60s、`PHASE_ONREADY` 30s；停止总预算 `STOP_TOTAL` 10s，其中排空 `STOP_DRAIN` 6s、OnStop `STOP_ONSTOP` 4s。数值以 [`internal/shared/tune/params.go`](../../../internal/shared/tune/params.go) 为准，用 `alonabot tune list` 查看生效值。

Core 通过 Bootstrap 的 `PhaseLimits` 下发配置、迁移和 OnStart 预算，通过 `ACTIVATE` 下发 OnReady 的绝对截止时间。握手和停止总预算由 Core 控制。

配置准备沿用 `PHASE_CONFIG`，覆盖 OnConfigLoad、补值与校正及 required 校验；`PHASE_MIGRATION` 用于数据库迁移。调整方式见[调优参数](../management/access/tuning.md)。

## 崩溃恢复

崩溃恢复窗口为五分钟，最多三次。组件自己的 Handler 与后台活动须响应取消。
