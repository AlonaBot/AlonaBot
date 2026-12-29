# Session 与调用

本页说明组件与 Core 如何建立连接、完成激活和互相调用，面向实现 SDK 或排查连接问题的维护者。
更新时机：帧格式、长度上限、Session 认证、激活阶段、调用规则或阶段预算变化时。

消息定义见 [contracts/proto/alonabot/v1](../../../contracts/proto/alonabot/v1)，分帧与调用由 [`internal/shared/wire`](../../../internal/shared/wire) 实现。

## 分帧

TCP 与 stdio 使用同样的帧：四字节无符号大端长度，后接 Protobuf `Envelope`。

- **长度**不含前缀本身，范围是 1～4,194,304 字节（4 MiB）。
- **坏帧**会结束 Session：长度为零、超限、内容截断或无法解码时，读取端不猜测下一帧的位置。
- **写入**：每条连接只有一个 writer。

TCP 连接由 Core 在 `127.0.0.1` 的随机端口上监听。使用 stdio 时，stdin 和 stdout 只传协议帧，日志写到 stderr。

## 认证与凭据

每次启动组件都会创建新的 Session 和 32 字节的 secret。组件在 `HELLO` 中出示 secret，Core 用恒定时间比较核对它，并核对组件身份与安装包摘要。

认证失败时，Core 直接关闭连接，不回复原因。认证通过后的失败会先发送 `SESSION_ERROR`。

`Bootstrap` 含有 secret、配置、数据库和 HTTP 凭据，不能写入日志。

## 激活顺序

激活完成后才开始业务调用：

1. `HELLO`：组件出示身份与 secret，提出支持的协议版本和能力。
2. `HELLO_ACK`：Core 返回协商结果，并在 `Bootstrap` 中下发代次、候选配置、[配置方案快照](#配置方案快照)、数据库描述、日志级别和各项限额。
3. `REGISTER`：组件准备好配置并执行完 `OnStart`，一次提交全部路由。Core 整份校验，有一条不合法就全部拒绝。
4. `PREPARED`：Core 接受注册。
5. `ACTIVATE`：Core 已把新代次写入状态库，通知组件激活。
6. `ACTIVATED`：组件执行完 `OnReady`，开始接收调用。

`OnActivated` 在 `ACTIVATED` 之后异步执行。各回调的用途见[生命周期回调](https://alonabot.github.io/docs/advanced/hooks#lifecycle-callbacks)。

## 配置方案快照

启动时的 [`Bootstrap`](../../../contracts/proto/alonabot/v1/control.proto) 和在线更新时的 [`sdk.profile.set_overrides`](../../../contracts/proto/alonabot/v1/profile.proto) 传递同一结构。SDK 校验整份快照后一次替换，更新失败时返回错误。

- `profile_overrides_json` 按配置文件 ID 保存有效字段覆盖。多个配置文件绑定同一方案时，各自都有一份覆盖。
- `config_presets.bindings` 将配置文件 ID 映射到当前组件的方案 ID。没有有效覆盖的命名方案仍保留绑定。`unbound_overrides_json` 按方案 ID 保存未绑定方案的有效覆盖，供显式读取。
- `InvocationContext.profile_id` 用空串表示 `default`。SDK 在接收调用时按该组件的绑定取值。缺少 `config_presets` 时，SDK 直接按配置文件 ID 读取覆盖。

v0.7.0 SDK 能读取普通配置文件的展开值。若 `default` 绑定了含有效覆盖的方案，该版 SDK 会拒绝这份快照，组件需要使用支持方案的 SDK。

## 调用与取消

- **编号**：一次调用由 `(session_id, initiator_side, call_id)` 标识。`call_id` 不为零，每个方向各自递增，在同一 Session 中不重复使用。
- **父调用**：组件处理 Core 的调用时，可以用 `parent_call_id` 发起子调用，并继承父调用的可信上下文。父调用必须在同一 Session 中且尚未结束。
- **期限**是绝对的 UTC 毫秒时间。子调用的期限不能晚于父调用。
- **缺省期限**为 `REQUEST_TIMEOUT`。发送含媒体、合并转发或扩展片段的消息时，SDK 改用调用方 Context 的期限；Context 没有期限时仍用缺省值。
- **取消**只是请求对方停下，已经产生的副作用不会撤销。
- **部分结果**：响应可以同时带有载荷和错误，调用方两者都要保留。

在途调用数或载荷字节数达到限额时，新调用立即返回 `RESOURCE_EXHAUSTED`，不排队等待。

## 阶段预算

| 阶段 | 参数 | 缺省值 | 由谁执行 |
| --- | --- | --- | --- |
| 握手 | `PHASE_HELLO` | 10 秒 | Core |
| 准备配置 | `PHASE_CONFIG` | 60 秒 | SDK，由 `Bootstrap` 下发 |
| 数据库迁移 | `PHASE_MIGRATION` | 15 分钟 | SDK，由 `Bootstrap` 下发 |
| `OnStart` | `PHASE_ONSTART` | 60 秒 | SDK，由 `Bootstrap` 下发 |
| `OnReady` | `PHASE_ONREADY` | 30 秒 | SDK，由 `ACTIVATE` 下发截止时间 |
| 停止 | `STOP_TOTAL` | 10 秒 | Core |

准备配置包括执行 `OnConfigLoad`、补缺省值、校正和检查必填项。停止的 10 秒包含等待在途调用结束的 `STOP_DRAIN`（6 秒）和 `OnStop` 的 `STOP_ONSTOP`（4 秒）。

缺省值以 [`params.go`](../../../internal/shared/tune/params.go) 为准，修改方法见[调优参数](../management/access/tuning.md)。异常退出后的重启与停用见[一个组件一个进程](../../concepts/process-model.md#一个组件一个进程)。
