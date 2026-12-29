# 命令与工具策略

本页说明命令策略、命令名覆盖、工具与托管操作策略的查询和修改，面向管理客户端作者与维护这些接口的贡献者。
更新时机：策略端点、返回字段、取值、约束范围或持久化规则变化时。

本页的路径省略 `/api/v1` 前缀。

## 命令策略

命令策略可以停用命令，或改变使用命令需要的权限。

### 命令策略端点

| 端点 | 作用 |
| --- | --- |
| `GET /plugins/{id}/policies` | 读取一个组件的命令、策略与名称 |
| `PUT /plugins/{id}/policies` | 保存一条覆盖 |
| `GET /commands/policies` | 一次读取全部已安装组件，`plugins` 以组件 ID 为键 |
| `PUT /commands/policies` | 一次保存多个组件的覆盖，全部成功或全部不保存 |
| `PUT`/`DELETE /plugins/{id}/commands/{route_id}/names` | [修改或恢复命令名](#命令名) |

两个 `GET` 都带强 `ETag` 和 `Cache-Control: private, no-cache`，用 `If-None-Match` 再次读取时，内容未变返回 304。

休眠组件的命令也会返回。没有命令的组件返回空的 `commands`，已保存的覆盖仍然保留。批量读取时任一组件失败，整个请求返回错误。

### 保存覆盖

```json
{"scope": {"kind": "group", "group": ["admin"]}, "permissions": ["chat_admin"], "enabled": null}
```

批量保存时写作 `{"items":[{"plugin_id":"demo","scope":{…},"permissions":…,"enabled":…}]}`，错误信息以 `items[N]` 指出出错的项。

| `scope.kind` | 作用范围 | 其他字段 |
| --- | --- | --- |
| `plugin` | 组件的全部命令 | 无 |
| `group` | 路径以 `group` 开头的命令 | `group` |
| `route` | 一条命令 | `route_id` |

- **`permissions`**：`null` 继承上层，`[]` 允许任何人，非空列表要求满足其中任一项。更具体的范围优先。
- **`enabled`**：`null` 继承。任一层停用时命令都停用，下层不能重新启用。声明为缺省停用的命令，需要在 `route` 范围启用。
- 两者都为 `null` 时删除这条覆盖。

### 约束范围

命令策略只约束命令路由，包括 `plugin` 范围的策略。事件路由由[全局拒绝、会话访问](profiles.md#会话访问)、配置文件的插件开关与路由声明的权限决定。

### 返回字段

| 字段 | 说明 |
| --- | --- |
| `default_locale` | 命令说明的缺省语言 |
| `overrides` | 各范围已保存的覆盖 |
| `commands` | 命令列表 |
| `shadows` | 被其他命令遮蔽的命令，包含 `path`、`winner` 和 `shadowed` |
| `invalid_names` | 无效的命令名覆盖与原因 |

每条命令包含：

| 字段 | 说明 |
| --- | --- |
| `route_id`、`descriptions` | 命令标识与各语言的说明 |
| `match` | 匹配方式：`path`、`regex`、`keyword`、`startswith`、`endswith`、`fullmatch` 或 `raw` |
| `regex`、`patterns`、`ignore_case` | 正则、文本模式，以及是否忽略大小写 |
| `enabled` | 应用策略后是否启用 |
| `dynamic_availability` | 是否登记了 `AvailableWhen` |
| `declared_permission`、`effective_permission` | 组件声明的权限，以及应用覆盖后的权限 |
| `declared_names`、`effective_names`、`has_names_override` | 声明的命令名、实际使用的命令名，以及是否有覆盖 |

两个权限字段使用相同的递归结构。`{"anyone":true}` 允许任何人，`{"user":"admin"}` 检查一个权限，`all` 要求全部满足，`any` 要求任一满足。下例的声明要求两项权限，覆盖后只要求任一项：

```json
{
  "declared_permission": {"all":{"children":[{"user":"admin"},{"user":"chat_admin"}]}},
  "effective_permission": {"any":{"children":[{"user":"admin"},{"user":"chat_admin"}]}}
}
```

修改策略时只提交 `overrides` 中对应范围的值，不要提交这两个字段。

### 命令名

`PUT /plugins/{id}/commands/{route_id}/names` 用新的名称**替换**命令的全部名称，`DELETE` 恢复组件声明的名称：

```json
{"names": [["weather"], ["天气"]]}
```

每个名称是一条命令路径。只有 `match` 为 `path` 的命令可以改名，与同一组件的其他命令重名时返回 409。

## 工具与托管操作策略

工具策略决定 Agent 能否调用工具、平台动作和插件提供的操作。

### 工具策略端点

`GET /tools/policies` 列出工具声明、当前代次的托管操作和已保存的覆盖，包括休眠组件的工具：

| 字段 | 说明 |
| --- | --- |
| `plugin_id`、`service`、`identities` | 提供方与工具标识 |
| `default`、`override` | 缺省策略与已保存的覆盖，没有覆盖时 `override` 为 `inherit`。没有声明的项，`default` 为 `unknown` |
| `effect` | 声明的副作用类别 |
| `permissions` | 管理员设置的权限要求 |
| `declared_permission`、`effective_permission` | 声明的权限，以及合并后的权限 |

`PUT /tools/policies` 修改一条或用 `{"items":[…]}` 批量修改，全部成功或全部不保存：

- **`policy`**：`allow` 直接执行，`confirm` 先请用户确认，`deny` 拒绝，`inherit` 使用缺省策略。
- **`permissions`**：触发调用的用户需要满足列表中的任一项，`null` 或 `[]` 清除要求。
- 省略的字段保留原值。`policy` 为 `inherit` 且 `permissions` 为 `null` 时删除覆盖。

`permissions` 只能收紧：用户还必须满足组件声明的权限。设置后，没有用户的后台调用会被拒绝。它在查找工具和执行工具时都会检查。

### 配置文件中的策略

`GET`/`PUT /profiles/{id}/tools` 读写一个配置文件的执行策略：

```json
{"items":[{"operation":{"plugin_id":"alonabot-adapter-telegram","name":"adapter.action/telegram.get_chat"},"policy":"confirm"}]}
```

- 每项用 `tool`（`组件 ID/工具名`）或 `operation` 指定目标。没有列出的项不变，任一项无效时全部不保存。
- `default` 读写的就是全局策略。`inherit` 只重置执行策略，保留 `permissions`。同一次请求中，对同一个全局项指定不同策略时返回 400。
- 其他配置文件的策略优先于全局策略，工具与操作分别保存。

### 平台动作的 Agent 策略

Adapter 的平台动作也使用工具策略：`plugin_id` 为 Adapter 的组件 ID，`service` 为 `adapter.action/<限定动作名>`。

- **缺省策略**：声明为只读的动作为 `allow`，写入、破坏性和没有标注副作用的动作为 `deny`。
- **多个版本**：同名动作的所有版本共用一条策略。列表显示其中最严格的副作用类别和缺省策略，以及全部版本声明的权限。执行时按请求的版本判断。
- **权限**：动作声明的权限与管理员设置的 `permissions` 都要满足。旧版 Adapter 没有声明时，不限制用户。
- **平台权限的范围**：`chat_admin` 等平台权限只在触发消息所在的会话内有效。目标是其他会话或账号时，只认 `user` 与 `admin`。
- **确认**：在触发调用的会话中发送，内容包含实际目标与参数。没有可以确认的用户时拒绝执行。确认后 Core 会重新检查策略，已被禁用的动作仍然拒绝。

这些策略只作用于 Agent，普通插件仍按实例、会话、声明与平台规则检查。Agent 查找动作时看不到无权使用的动作，执行时还会再次检查。

Adapter 没有运行时，列表中没有它当前的声明，但已保存的覆盖保留。换用另一个组件 ID 的 Adapter 时，旧覆盖不会转移。

### 动态操作的持久化

插件在运行时登记的操作，在返回成功之前写入 `plugin_operation` 表，卸载时随安装记录一起清理。它们的策略键在休眠与恢复后保持不变。

工具服务的协议见[工具服务](../../protocol/builtin-services.md#工具服务)，SDK 的确认用法见[每次操作都请求确认](https://alonabot.github.io/docs/advanced/tools#需要人工确认)。
