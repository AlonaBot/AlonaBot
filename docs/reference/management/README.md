# Core 管理 API 与运行机制

本目录说明管理端点、认证、设置语义、组件安装与配置、会话与策略、休眠、日志与追踪等运行管理契约，面向 WebUI、CLI 等客户端的作者与 Core 贡献者。操作步骤与命令行用法见[文档站](https://alonabot.github.io/docs/usage/manage)。
更新时机：新增、改名或删除本目录的直接子项时。

| 子项 | 内容 |
| --- | --- |
| [`api.md`](api.md) | 基址、错误、端点索引、Core 身份与生命周期端点、WebUI 后台 |
| [`access/`](access/README.md) | 管理认证、Core 设置、HTTP 入口、出站代理、秘密读取、渲染服务与调优参数 |
| [`components/`](components/README.md) | 组件安装、源码构建、镜像、商店、包信息与配置更新 |
| [`conversations/`](conversations/README.md) | Adapter 实例、配置文件、策略、插件数据与休眠 |
| [`observability/`](observability/README.md) | 日志、执行记录、用量、实时任务、追踪、诊断包与调试接口 |
