# 未发布

## 新增

- 新增管理端点 `GET /api/v1/core/telemetry?window=5m|15m|30m`，提供宿主机摘要、Core 与各组件进程树的实时 CPU%、常驻内存（RSS）、运行时长、按角色汇总及 30 分钟纯内存历史采样；`GET /api/v1/core` 响应补充 `started_at`。
- 新增 Core 生命周期管理与原子自更新端点：`GET /api/v1/core/lifecycle`、`POST /api/v1/core/lifecycle/restart`、`POST /api/v1/core/lifecycle/shutdown`、`GET /api/v1/core/update/status` 与 `POST /api/v1/core/update/apply`，支持运行形态检测、在途任务并发 409 互斥、SHA256 与 `--version` 预检、`.bak` 备份替换及跨平台平滑重启。Windows 自更新在具备中断恢复流程前关闭，请在宿主机更新发行归档。
