# 媒体传输与授权

本页说明媒体上传、引用与授权范围的规则，面向收发图片、语音、视频和文件的组件作者。
更新时机：媒体分块、校验或授权规则变化时。

## 上传与引用

媒体不塞进普通调用。上传按 1 MiB 分块并在提交时校验 SHA-256，得到绑定所有者 Session 和消费范围的 `MediaRef`；授权只能等同或收窄（[`media.proto`](../../../contracts/proto/alonabot/v1/media.proto)）。

## 可信 MIME

可信 `MediaSource.mime=6` 为 string，由 Core 在授权媒体时填写。
