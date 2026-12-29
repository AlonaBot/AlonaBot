# 媒体传输与授权

本页说明媒体上传、引用与授权范围的规则，面向维护媒体通道与 SDK 的贡献者。
更新时机：媒体分块、校验或授权规则变化时。

插件如何收发媒体见文档站的[媒体、转发与引用](https://alonabot.github.io/docs/advanced/media)。

## 上传与引用

媒体不放进普通调用。SDK 按 1 MiB 分块上传，Core 在提交时校验 SHA-256，并返回绑定所有者 Session 和消费范围的 `MediaRef`，字段见 [`media.proto`](../../../contracts/proto/alonabot/v1/media.proto)。

转授时，新令牌的范围只能等同或收窄，有效期与原令牌相同。

## 可信 MIME

可信 `MediaSource.mime` 由 Core 在授权媒体时填写。
