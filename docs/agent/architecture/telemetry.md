# 资源遥测采集

本页说明 Core 与组件进程资源用量的采集、保存与读取路径，面向修改遥测采样或遥测端点的贡献者。
更新时机：采样对象、历史缓冲或读取端点变化时。

`internal/core/telemetry` 负责后台周期采集 Core 主进程及各独立组件进程树（经 `internal/core/process.SampleTrees` 纯 Go 跨平台采集）的整机归一化 CPU%、常驻内存（RSS）与运行时间，并在内存中维护固定容量环形历史缓冲（零 SQLite 写入开销）。`internal/app` 装配采样器并注入 `manage.Options.Telemetry`，管理 API 经 `GET /api/v2/core/telemetry` 提供只读快照，同时 `GET /api/v2/core` 返回 Core 启动时刻 `started_at`。
