# 未发布

## 新增

- 新增管理端点 `GET /api/v1/core/telemetry?window=5m|15m|30m`，提供宿主机摘要、Core 与各组件进程树的实时 CPU%、常驻内存（RSS）、运行时长、按角色汇总及 30 分钟纯内存历史采样；`GET /api/v1/core` 响应补充 `started_at`。

## 变更

- **SDK 源码接口变更**：`sdk/bus` 与 Core 内部同名包改为 `pubsub`；`sdk.Context` 按命令、事件、Rule、服务、任务、订阅、Hook 和延续拆分。插件需按回调类型更新参数，等待消息改用 `ContinuationContext`；迁移示例见[源码开发](../../docs/development.zh-CN.md#按回调选择-context)。协议与投递语义保持原样。
