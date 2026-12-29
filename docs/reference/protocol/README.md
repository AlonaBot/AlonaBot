# 协议参考

本目录说明组件与 Core 之间的协议行为，面向实现 SDK、Adapter 或排查协议问题的维护者。消息与字段以 [Protobuf 定义](../../../contracts/proto/alonabot/v1) 为准，这里只写字段看不出来的语义、时序和条件。
更新时机：新增、改名或删除本目录的页面时。

用 Go SDK 写组件时不需要读本目录，见[组件开发文档](https://alonabot.github.io/docs/advanced/services)。

| 页面 | 内容 |
| --- | --- |
| [`session.md`](session.md) | 帧格式、认证、激活顺序、调用规则与阶段预算 |
| [`versioning.md`](versioning.md) | 协议版本与能力协商 |
| [`services.md`](services.md) | 服务的调用、发现、重入、延续与流式传输，Adapter 批量入站 |
| [`builtin-services.md`](builtin-services.md) | 命令菜单、命令目录、平台动作、工具与渲染设置 |
