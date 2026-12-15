# 协议与 Session

协议定义在 [`contracts/proto/alonabot/v1`](../../../contracts/proto/alonabot/v1)，Core 和 SDK 共用 [`internal/wire`](../../../internal/wire) 实现。

组件与 Core 在一条连接上交换长度前缀的 Protobuf 帧；组件经固定的握手与注册顺序进入可用状态，之后双方按调用编号收发带期限、可取消、可返回部分结果的调用。版本与能力协商见[协议版本](../../reference/protocol/versioning.md)，帧格式见[分帧](../../reference/protocol/session.md#分帧)，握手顺序与调用规则见[Session 与调用](../../reference/protocol/session.md)。

## 为什么在启动时固定注册

注册在启动时一次性固定，权限和启用状态由 Core 在运行时动态决定，这样 Core 能在派发前就知道每个组件声明了什么。同一套帧格式同时用于 TCP、stdio 和同进程模式，SDK 不需要区分运行方式。
