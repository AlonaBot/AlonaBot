# 接口参考

本目录存放按查表方式使用的 Core 侧接口参考，面向组件作者与维护者核对端点、参数与契约。SDK 用法见[组件开发文档](https://alonabot.github.io/docs/tutorial/project)与 `sdk/` 的 go doc 注释；参考页只写现状，版本迁移见[升级到 v0.6](../agent/development/upgrade-v0.6.md)。
更新时机：新增、改名或删除本目录的直接子项时。

| 子项 | 内容 |
| --- | --- |
| [`agent/`](agent/README.md) | Agent、模型、钩子与 Goal 契约 |
| [`protocol/`](protocol/README.md) | 帧、Session、能力协商与固定服务协议 |
| [`message/`](message/README.md) | 消息模型、收发、回执、扩展资源与归档 |
| [`management/`](management/README.md) | Core 管理 API 与运行管理 |
