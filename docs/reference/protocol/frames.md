# 分帧

本页说明 TCP 与 stdio 传输上的帧格式、长度限制与保留的帧编号，面向实现或排查协议传输的维护者。
更新时机：帧格式、长度上限或 `FrameKind` 变化时。

当前消息类型与字段号由 [contracts/proto/alonabot/v1](../../../contracts/proto/alonabot/v1) 定义，[wire 运行时](../../../internal/wire) 实现分帧与 Session 调用。

## 帧格式

TCP 与 stdio 均使用四字节无符号大端长度，后接 Protobuf Envelope。长度不含前缀，须为 1～4,194,304 字节，即帧上限固定为 4 MiB。零长度、超限、截断或无法解码的帧使 Session 失败，读取端不猜测下一帧边界。每条连接只有一个 writer。Core 持有回环 TCP listener（`127.0.0.1:0`）直到结束。

## 保留的帧编号

已删除的 `Heartbeat` 帧（`FRAME_KIND_HEARTBEAT`）的编号与名称在 `FrameKind` 中保留为 reserved，见 [envelope.proto](../../../contracts/proto/alonabot/v1/envelope.proto)。
