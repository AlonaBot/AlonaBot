# 可用状态

本页规定 SDK 与 Agent/Core 实现方共用的公开契约。四类 Builder、OnSleep、llm.Generate 已提供 SDK 实现。Agent 工具循环、钩子调度、注入、改写及 Goal 执行由 Agent 服务实现；Core 运行时已支持服务发现、重入、角色授权与增量路由，通过对应能力协商启用。

按可用性分两组交付：

| 交付项 | 当前版本完成程度 |
|---|---|
| 四类 matcher builder | 完成 SDK 实现及调用方调整 |
| `OnSleep` | 完成 SDK 实现，消费已有 `STOPPING(IDLE)` |
| `llm.Generate` | 完成命名及调用接口调整，复用现有生成服务 |
| `agent.Run`、AI 钩子、流式接口、Goal | 定义完整接口、数据契约及 SDK 调用／注册入口 |
| 服务发现、角色授权、回调重入、流式传输 | Core 运行时已支持，按会话协商四项能力 @1 |

依赖尚未实现的能力时，沿用 capability 协商返回明确的未支持错误；Agent 服务尚未注册时保留 `NotFound`。文档分别标注“契约已定义”和“运行时已支持”。

## Matcher builder

`Plugin` 和 `SubPlugin` 提供下表的匹配入口。`CommandGroup` 提供路径命令的 `Command`、`Group` 和 `Permission`。详见[路由注册](../../development/route-registration.md)。

| 入口 | 返回类型 |
|---|---|
| `Command(path ...string)` | `*CommandBuilder` |
| `Keyword` | `*TextBuilder` |
| `StartsWith` | `*TextBuilder` |
| `EndsWith` | `*TextBuilder` |
| `FullMatch` | `*TextBuilder` |
| `Regex(expr string)` | `*RegexBuilder` |
| `Raw()` | `*RawBuilder` |

能力表固定为：

| 方法 | Command | Text | Regex | Raw |
|---|:---:|:---:|:---:|:---:|
| `Permission` | ✓ | ✓ | ✓ | ✓ |
| `Priority` | ✓ | ✓ | ✓ | ✓ |
| `Rule` | ✓ | ✓ | ✓ | ✓ |
| `Continue` | ✓ | ✓ | ✓ | ✓ |
| `Handle` | ✓ | ✓ | ✓ | ✓ |
| `Menu` | ✓ | | | |
| `Alias` | ✓ | | | |
| `Args` | ✓ | | | |
| `Optional` | ✓ | | | |
| `RawTail` | ✓ | | | |
| `Description` | ✓ | | | |
| `UsageKey` | ✓ | | | |
| `Silent` | ✓ | | | |
| `ID` | | ✓ | ✓ | ✓ |
| `IgnoreCase` | | ✓ | | |

### 注册状态

组装器共享私有注册状态。`Continue()` 返回对应的延续组装器，其他链式选项保留当前组装器类型。正则大小写通过表达式 `(?i)` 控制。

### 消息分发与过滤

`message.created` 依次经过路径命令、上述五种文本匹配、Agent 消息事件、Raw 和其余消息事件，各阶段内按优先级排序。已识别的路径命令保留对后续文本匹配及 Raw 的屏蔽；通过 Rule 的文本命令设置命令消费状态，`NotCommand()` 据此跳过。

Agent 的事件 Handler 可在成功登记对话延续后调用 `StopPropagation()`，结束原消息的后续分发。

事件 `MessageFilter` 保留 `ToMe`、`ChatTypes` 和唤醒词的 OR 语义；`TriggersConfig` 按所选 `mention/private/wake_word` 判断。多个 `Rule` 按 AND 求值，`Any` 按 OR 求值，均保留短路和错误。

`Regex(".*")` 仍属于文本命令；在 `On(MessageCreated).Rule(...)` 内执行的正则随所属事件路由排序。

### 菜单发布

`Menu()` 表示参与菜单发布；实际发布资格继续取决于生效主名是否为单 token，以及现有权限、Profile、前缀和平台条件，保留管理员改名后的行为。

## 休眠生命周期

```go
func (p *Plugin) OnSleep(fn func(context.Context) error)
```

- 每个插件最多注册一次。
- 收到 `STOPPING(reason=IDLE)` 时执行 `OnSleep`，随后在剩余预算内执行 `OnStop`。
- 两者共享原有停止截止，无新增超时。
- `OnSleep` 返回错误或 panic 时记录完整错误，继续剩余关闭流程。
- 唤醒后的初始化继续使用 `OnStart`、`OnReady`。
