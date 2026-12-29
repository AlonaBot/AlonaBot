# 配置文件与会话访问

本页说明配置文件（Profile）的管理端点、指派规则、覆盖内容、聊天目录与会话访问，面向管理客户端作者与维护配置文件的贡献者。
更新时机：配置文件端点、指派规则、会话访问判断或字段替换规则变化时。

本页的路径省略 `/api/v1` 前缀。

## 配置文件

配置文件保存一组会话使用的设置：启用哪些插件、各组件使用哪个配置方案、平台与消息选项、工具策略和会话访问。

| 端点 | 作用 |
| --- | --- |
| `GET /profiles` | 列出配置文件 |
| `POST /profiles` | 新建，接收 `name`、`color` 和可选的 `copy_from` |
| `PATCH /profiles/{id}` | 修改 `name` 或 `color` |
| `DELETE /profiles/{id}` | 删除。使用它的会话改用下一级配置文件 |
| `GET /profiles/assignments` | [读取全部指派](#会话指派) |
| `GET`/`PUT /profiles/{id}/session-access` | [会话访问](#会话访问) |
| `GET /profiles/{id}/plugins`、`PATCH /profiles/{id}/plugins/{plugin_id}` | [插件开关与配置覆盖](#插件开关与配置覆盖) |
| `POST /profiles/{id}/plugins/{plugin_id}/prune` | 删除无效的覆盖，返回 `removed` |
| `GET`/`PUT /profiles/{id}/platform` | [平台与消息](#平台与消息) |
| `GET`/`PUT /profiles/{id}/tools` | [工具策略](policies.md#配置文件中的策略) |

- 名称为 1～32 个字符，不能重复，重复时返回 409。
- 缺省配置文件 `default` 不能删除。
- `copy_from` 复制组件开关和方案绑定，两个配置文件继续共用原方案。删除配置文件会解除它的绑定，方案仍保留。

### 已提交但刷新失败

保存已经提交、但刷新运行状态失败时，错误响应带有 `"committed": true` 和 `result`。此时设置已经保存，不需要重新提交。

## 会话指派

Core 按以下顺序为会话选择配置文件：

1. 会话单独指派的配置文件。
2. 会话所在实例的缺省配置文件。
3. `default`。

| 端点 | 请求体 |
| --- | --- |
| `PUT /profiles/assignments/sessions` | `{"session":"tg1:group:-100123","profile":"work"}` |
| `PUT /profiles/assignments/instances/{instance}` | `{"profile":"work"}` |

`profile` 为 `null` 时解除指派。`GET /profiles/assignments` 返回两者：

```json
{"instances": {"tg1": "work"}, "sessions": [{"session": "tg1:group:-100123", "profile": "work"}]}
```

## 插件开关与配置覆盖

`GET /profiles/{id}/plugins` 为每个已安装的插件和 Agent 返回 `plugin_id`、`enabled` 和 `preset_id`。缺省启用组件，`preset_id` 为空时使用组件的基础配置。配置文件 `default` 也可以绑定命名方案。

`PATCH /profiles/{id}/plugins/{plugin_id}` 接收以下可选字段。开关、绑定、需要新建的方案和字段覆盖在同一事务中提交，校验或写入失败时全部撤销。

| 字段 | 行为 |
| --- | --- |
| `enabled` | 仅控制这个配置文件中的组件开关。 |
| `preset_id` | 指定该组件的方案 ID。传空串或 `"default"` 解除绑定，省略时沿用当前绑定。 |
| `overrides` | 直接修改本次选中的方案。没有命名方案时，Core 为此配置文件新建并绑定一个方案。配置文件 `default` 拒绝直接提交字段覆盖。 |

例如，`{"enabled":true,"preset_id":"news"}` 同时启用组件并绑定它的 `news` 方案。只要请求还包含 `overrides`，共用该方案的其他配置文件也会看到这次字段修改。

`alonabot profile set default <plugin-id> <field-path> <json-value>` 和 `alonabot profile unset default <plugin-id> <field-path>` 先查询目标组件的绑定。已绑定时，命令直接修改共享方案，`unset` 删除该字段的覆盖。未绑定时，命令修改基础配置的 Pending。查询失败或缺少绑定信息时，命令停止写入。

### 组件配置方案

方案名称为 1～32 个字符，在同一组件内唯一。列表项包含 `id`、`plugin_id`、`name`、公开字段 `overrides`、失效项 `invalid` 和引用该方案的 `profile_ids`。

| 端点 | 作用 |
| --- | --- |
| `GET /presets` | 列出已安装组件的全部命名方案 |
| `GET /plugins/{plugin_id}/presets` | 按创建顺序列出一个组件的方案 |
| `POST /plugins/{plugin_id}/presets` | 提交 `name`，可用 `copy_from` 复制同组件方案，再应用 `overrides`。返回新方案的 `id` 和 `name` |
| `PATCH /plugins/{plugin_id}/presets/{preset_id}` | 修改 `name` 或 `overrides`，保留现有绑定 |
| `DELETE /plugins/{plugin_id}/presets/{preset_id}` | 删除方案并解除全部引用，组件开关保持原值 |
| `POST /plugins/{plugin_id}/presets/{preset_id}/prune` | 清理失效覆盖，返回 `removed` 路径列表 |

`overrides` 按字段路径提交完整值，省略的路径保留原值，`null` 删除该路径的覆盖。要单独调整一个配置文件，先复制方案，再把该配置文件绑定到副本。单个组件的下发预算按[展开后的有效覆盖与方案索引](../access/tuning.md)计算。

组件声明变化后，失效记录仍保留在方案中。`invalid` 按路径列出原因，包括 `schema unavailable`（无可用声明）、`unmarked`（字段未标记为可覆盖）和 `type`（值不符合声明）。按配置文件调用 `prune` 会清理它绑定的共享方案，未绑定时返回空列表。

### Agent 开关

Agent 也使用 `enabled`，缺省启用。关闭后，该配置文件下的会话停止使用 Agent，其他插件代这些会话发起的 Agent 请求也会被拒绝。

管理员仍可以按原来的命令权限执行 `/agent on`。只切换开关时，触发方式和其他覆盖不变。

## 平台与消息

`PUT /profiles/{id}/platform` 整体替换以下设置，省略的字段不再覆盖，改用 `default` 的值：

| 字段 | 说明 |
| --- | --- |
| `command_prefixes` | 命令前缀，不能为空列表 |
| `reply` | 回复方式：`command_denied`、`mention_sender`、`quote`、`prefix` 和 `forward_threshold` |

`default` 的设置保存在 `core_config.json` 中，提交时需要给出 `command_denied` 以外的全部字段。

## 会话访问

会话访问决定机器人在哪些会话中工作。`GET`/`PUT /profiles/{id}/session-access` 读取或整体替换：

```json
{"mode":"allow","sessions":["main:group:-100123#42"]}
```

| `mode` | 行为 | 列表为空时 |
| --- | --- | --- |
| `all`（缺省） | 允许全部会话，列表保存但不使用 | 允许全部 |
| `allow` | 只允许列表中的会话 | 拒绝全部 |
| `deny` | 只拒绝列表中的会话 | 允许全部 |

被拒绝的会话不会触发命令，也不会进入 Agent 和插件的事件处理，Core 还会拒绝向它发送消息。

- 话题与所在的聊天分别匹配。
- 列表中的实例必须已经配置，可以处于停止状态。
- 每次最多提交 1000 项，重复项只保留第一次，省略 `sessions` 会清空列表。
- 升级时展开的名单可能超过 1000 项，它会完整返回并继续生效。提交超过上限的名单会报错，原名单不变。

### 全局拒绝

`GET`/`PUT`/`DELETE /core/denies` 管理对所有配置文件生效的拒绝名单：

```json
{"users":["telegram:12345"],"chats":["telegram:group:-100123"]}
```

- 使用平台 ID，因此对该平台的所有实例和话题生效，会话不能带话题。
- 被拒绝的用户不能使用命令，管理员也不例外。被拒绝的会话不处理事件，也不能发送消息。
- `PUT` 整体替换，`DELETE` 只移除给出的项。两个数组都必填。

## 聊天目录

聊天目录记录 Core 见过的会话。

`GET /chats` 接收 `q`、`adapter_id`、`chat_type`、`offset` 和 `limit`，返回 `chats` 和 `total`。`chat_type` 为 `private`、`group`、`channel` 或 `other`。

- 每项以 `session` 为身份，另有 `title`、`instance_id`、`adapter_id`、`chat_type` 和 `last_active_at`。
- 实例从配置移除后，仍能从 `adapter_id` 得知会话所属的平台。
- 每页缺省 50 项，上限见[调优参数](../access/tuning.md#分页上限)。

`DELETE /chats?session=<sid>` 在同一事务中解除会话的指派并删除目录记录，实例已从配置移除时也可以使用。`sid` 需要 URL 编码。

## 组件使用的服务

`core.profile.list` 和 `core.profile.current` 的 `ProfileSummary.preset_id` 表示调用组件在该配置文件中绑定的方案。空串表示基础配置。

`core.profile.set` 修改当前会话所选方案的字段。响应返回 `preset_id`、`preset_name`、绑定同一方案的 `affected_profile_ids` 和这些配置文件的 `affected_sessions` 总数。使用基础配置时，统计范围为未绑定命名方案的配置文件，`reloading` 表示已安排重载。各项服务的调用条件见[配置文件解析](../../../architecture/runtime/profile-resolution.md#修改配置文件)。

以下服务只供当前安装的 Agent 在有效调用中使用：

| 服务 | 请求 | 返回 |
| --- | --- | --- |
| `core.profile.set_agent` | `google.protobuf.BoolValue`，父调用必须是对应的管理员启停命令 | 当前配置文件的 `ProfileSummary` |
| `core.profile.check_agent` | 含完整 sid 的 `google.protobuf.StringValue` | `google.protobuf.BoolValue`，会话的配置文件是否启用该 Agent |

### 字段批量替换

`core.profile.replace_field` 在组件自己的基础配置、Pending 和全部命名方案中查找与 `old_value_json` 相等的字段值，替换为 `new_value_json`。新值为空或 `null` 时删除该值。字段必须允许配置文件覆盖，秘密字段不能替换。

每个共享方案只修改一次。`updated_profiles` 列出引用已修改方案的配置文件，未绑定的方案也参加替换。

它要求 `ProfileReplaceFieldRequest.admin_grant` 携带当前私有管理页请求的凭证：

1. 请求依赖管理身份通过认证时，Core 签发 `X-Alonabot-Admin-Grant`。
2. 插件在 handler 内[读取凭证](https://alonabot.github.io/docs/advanced/http#访问地址登录与管理员凭证)并传入。
3. 请求返回后，凭证立即失效。

凭证绑定插件与 Session 代次。只靠 `Anyone` 或 `Check` 通过的请求，以及转发给 WebUI 后台的请求，都没有凭证。

响应的 `updated_base` 为 `true` 时，基础配置已经保存，组件在本次请求结束后异步重载，同一请求内多次替换只重载一次。重载后 Core 更新已有 Pending 的基线。重载失败的完整错误写入 Core 日志。
