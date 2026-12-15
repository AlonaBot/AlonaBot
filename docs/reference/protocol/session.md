# Session 与调用

本页说明组件 Session 的认证与凭据、激活顺序、调用匹配与取消规则以及各阶段预算，面向实现 SDK、排查会话生命周期的维护者与组件作者。
更新时机：Session 认证、激活阶段、调用规则或阶段预算变化时。

## 认证与凭据

每次启动组件创建新 Session 与 32 字节 secret；认证恒时核对 secret，并核对身份、digest 和协议版本。stdio 的 stdin/stdout 传输协议帧，stderr 输出日志。Bootstrap 中的秘密、配置、数据库及 HTTP 凭据须留在日志之外。

## 激活顺序

激活顺序为 HELLO → HELLO_ACK/Bootstrap → REGISTER → PREPARED → ACTIVATE → OnReady → ACTIVATED，激活后才开始普通业务调用。SDK 在 ACTIVATED 之后异步执行 `OnActivated`，见[生命周期回调](../sdk/lifecycle.md#协议就绪回调)。

## 调用与取消

调用按 `(session_id, initiator_side, call_id)` 匹配。call ID 非零、按方向单调递增，在同一 Session 内不复用。父调用须为同一 Session 中仍在途的 Core 发起调用。deadline 为绝对 UTC 毫秒，子调用沿用或缩短父期限。取消为协作式，已完成的副作用保留。

载荷与 ErrorInfo 可同时存在以表示部分结果，调用方须保留两者。请求默认超时为 30 秒。Session 失败时，挂起调用取得真实错误；认证无效时关闭连接，避免暴露凭据。

## 阶段预算

阶段预算默认 HELLO 10s、配置 60s、迁移 15m、OnStart 60s、OnReady 30s；停止总预算 10s，其中排空 6s、OnStop 4s。

配置准备沿用 `internal/tune` 的 `PHASE_CONFIG`（缺省 60s），覆盖 OnConfigLoad、补值与校正及 required 校验；`PHASE_MIGRATION`（缺省 15m）用于数据库迁移。调整方式见[调优参数](../management/tuning.md)。

## 崩溃恢复

崩溃恢复窗口为五分钟，最多三次。组件自己的 Handler 与后台活动须响应取消。
