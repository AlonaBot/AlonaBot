# 协议参考

本目录说明组件与 Core 之间的帧、Session、版本与能力协商及各固定服务的协议行为，面向实现 SDK、Adapter 与排查协议问题的维护者和组件作者。字段编号以 [Protobuf 定义](../../../contracts/proto/alonabot/v1) 为准，本目录解释语义、时序和调用条件。
更新时机：新增、改名或删除本目录的页面时。

| 页面 | 内容 |
| --- | --- |
| [`versioning.md`](versioning.md) | 协议版本、主版本检查与能力协商 |
| [`frames.md`](frames.md) | 帧格式与保留的帧编号 |
| [`session.md`](session.md) | Session 认证、激活顺序、调用与阶段预算 |
| [`services.md`](services.md) | 服务调用、发现、重入与流式传输 |
| [`command-menu.md`](command-menu.md) | 平台命令菜单协议 |
| [`tool-services.md`](tool-services.md) | 工具路由、调用与固定服务 |
| [`render-settings.md`](render-settings.md) | 渲染设置固定服务 |
