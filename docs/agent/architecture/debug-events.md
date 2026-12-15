# 调试事件注入

本页说明管理端注入的调试事件如何进入正常路由、观察器如何汇总结果，面向修改调试接口或 Router 观察器的贡献者。
更新时机：调试事件的注入路径、观察器或锁外等待规则变化时。

端点与 CLI 见[调试接口](../../reference/management/observability/debug.md)。

调试事件经管理认证后的 `POST /api/v2/debug/events` 注入运行实例，复用入站身份、平台权限、媒体登记与正常路由，保留真实 Adapter 的接收游标。Router 的短期观察器按来源事件与 trace 汇总实际 Handler 的 Outcomes、调用前参数解析/准入的 Diagnostics 及实际发送回执；调试观察和平台调用在管理元数据写锁及 GC 临界区外等待，各自沿用实例代次、菜单 worker 与 Core 生命周期。真正元数据写入继续串行并按原顺序回收。请求结束或取消即释放观察器，Core 和组件继续运行。`sdk/debug` 对外转换标准 SDK 消息与结果；`plugintest.Connect` 只持有客户端 context。
