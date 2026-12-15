# 匹配器

本页说明 `Plugin` 和 `SubPlugin` 上的消息匹配入口、各组装器的链式选项与共享注册状态，面向登记命令和文本匹配的插件作者。
更新时机：匹配入口、组装器类型或链式选项变化时。

## 匹配入口

`Plugin` 和 `SubPlugin` 提供下表的匹配入口。`CommandGroup` 组织路径命令，提供 `Command`、`Group` 和 `Permission`，见[命令登记](command-registration.md#命令组与权限)。文本匹配、Raw 与事件登记在 `Plugin` 或 `SubPlugin` 上，稳定身份可用 `.ID` 指定；Hook 在 `Plugin` 和 `SubPlugin` 上按稳定路由 ID 登记。

| 入口 | 返回类型 |
|---|---|
| `Command(path ...string)` | `*CommandBuilder` |
| `Keyword` | `*TextBuilder` |
| `StartsWith` | `*TextBuilder` |
| `EndsWith` | `*TextBuilder` |
| `FullMatch` | `*TextBuilder` |
| `Regex(expr string)` | `*RegexBuilder` |
| `Raw()` | `*RawBuilder` |

## 链式选项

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
| `NoUsage` | ✓ | | | |
| `ID` | | ✓ | ✓ | ✓ |
| `IgnoreCase` | | ✓ | | |

正则大小写通过表达式标记 `(?i)` 控制。

## 注册状态

[各 builder](../../../sdk/builders.go) 共享私有注册状态。`Permission`、`Priority`、`Rule` 等链式选项保留当前组装器类型。`Continue()` 返回对应的延续组装器，随后用 `Handle` 登记回调。

## 正则所属阶段

`Regex(".*")` 仍属于文本命令，在文本命令阶段执行；在 `On(MessageCreated).Rule(...)` 内执行的正则随所属事件路由排序。分发顺序见[事件、消息与路由](../../agent/concepts/events-routing.md#一条消息的处理顺序)。
