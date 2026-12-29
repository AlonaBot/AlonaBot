# 组件配置更新

本页说明管理端如何读取、编辑、校正和应用组件配置，以及操作状态的含义，面向管理客户端作者与维护配置流程的贡献者。
更新时机：配置端点、编辑基线、重载判定或应用状态变化时。

组件的配置有两份：

- **Active**：当前生效的配置。每次变化都会得到新的修订号。
- **Pending**：保存后尚未生效的草稿。

普通配置页先保存 Pending，再应用。模型页保存后自动应用。插件、Agent、Adapter 与带后台进程的 WebUI 使用同一套规则。

由库模式的宿主用代码提供的配置只能查看，不能编辑。

## 端点一览

路径都以 `/api/v1/plugins/{id}` 开头：

| 端点 | 作用 |
| --- | --- |
| `GET /config` | [读取配置](#读取配置) |
| `PUT /config/pending`、`PATCH /config/pending` | [保存 Pending](#编辑-pending) |
| `DELETE /config/pending` | 丢弃 Pending |
| `POST /config/import` | 把编辑文件 `config.json` 导入 Pending |
| `POST /config/prune` | [清理无效的键](#配置校正与清理) |
| `POST /config/apply` | [应用配置](#应用配置) |
| `GET /config/operations/{operation_id}` | 查询一次应用的实际结果 |
| `POST /reload` | 用 Pending 建立新[代次](installation.md#代次)并提交。没有 Pending 时读取编辑文件 `config.json` |
| `GET /config/options`、`POST /config/options/resolve` | [读取字段的候选项](#字段候选项) |
| `GET /i18n` | [读取翻译](#组件翻译) |

`GET /api/v1/plugins/resources` 一次读取[全部组件的表单与翻译](#批量读取翻译与表单)。

## 读取配置

`GET /config` 的响应：

| 字段 | 说明 |
| --- | --- |
| `active`、`active_generation`、`active_revision` | 生效配置，以及它的代次和修订号 |
| `pending` | 草稿，包含 `base_generation`、`base_revision` 与 `config`；没有草稿时为 `null` |
| `schema` | 配置表单的声明 |
| `corrections` | 对生效配置做过的[校正](#配置校正与清理) |
| `unknown` | 生效配置中没有声明的键，只列出路径 |

- **秘密**只显示是否已设置，写作 `{"$secret_set":true}`。涉及秘密的校正记录不含 `original`。读取原值见[查看已保存的秘密](../access/secrets.md)。
- **首次启用之前** `active_generation` 为空，`active` 与 `pending` 返回补齐缺省值后的配置。
- **缓存**：响应带强 `ETag` 和 `Cache-Control: private, no-cache`。用 `If-None-Match` 再次读取，内容未变时返回 304。

## 编辑 Pending

```json
{"base_generation": "…", "base_revision": 7, "config": {"auto_parse": false}}
```

- `PUT` 用 `config` 提交完整配置。`PATCH` 用 `patch` 提交 RFC 7396 补丁，合并到现有的 Pending；没有 Pending 时合并到生效配置。
- 两者都要带上读取时得到的基线：`base_generation` 填 `active_generation`，`base_revision` 填 `active_revision`。基线已过期时返回 409。
- 旧客户端可以省略 `base_revision`，此时只检查代次。
- 从未启用过的组件使用空的 `base_generation` 和修订号 0，首次启用时采用这份 Pending。没有 Pending 时读取编辑文件 `config.json`，文件也不存在时使用空配置。

### 秘密字段

- 只在需要修改的位置提交新的明文，不要提交 `{"$secret_set":true}` 或 Core 的秘密引用，否则返回 400。
- 省略的秘密沿用同一位置的旧值，`null` 表示删除。
- `template` 与 `template_list` 的同一位置换成其他模板时，不沿用旧模板的秘密。

### 开发组件

开发组件保存 Pending 时立即应用，响应的 `operation` 是应用结果。不带 `base_revision` 的旧客户端则直接写入编辑文件并重启组件。

## 应用配置

`POST /config/apply`：

```json
{"operation_id": "唯一标识", "base_generation": "…", "base_revision": 7}
```

响应字段：

| 字段 | 说明 |
| --- | --- |
| `operation_id`、`revision` | 操作标识与生效后的修订号 |
| `state` | [操作状态](#应用状态与结果核对) |
| `mode` | `none` 没有变化，`hot` 热更新，`restart` 经重启生效 |
| `changed_paths` | 发生变化的字段路径 |
| `error_message` | 失败原因，已脱敏 |

### 热更新还是重启

配置 Schema 中的字段可以声明 `"reload":"hot"` 或 `"reload":"restart"`，缺省为 `restart`。Core 比较的是经过 `OnConfigLoad`、补缺省值和校正之后的有效值：秘密解析后比较，对象忽略键的顺序，数字按数值比较，数组保留顺序。

| 变化 | 结果 |
| --- | --- |
| 没有变化 | `none`，修订号与进程都不变 |
| 全部是 `hot` 字段 | `hot`，在当前 Session 内一次发布新配置，执行一次回调。处理中的调用继续使用原来的配置 |
| 含有 `restart` 字段或未声明的键 | `restart`，重启后全部变化一起生效 |

- 普通对象按发生变化的子字段判断。
- 列表、字典与模板的选择发生变化时，按整个字段的声明判断。

### 组件不在运行时

| 组件状态 | 应用的行为 |
| --- | --- |
| 休眠 | 先唤醒原代次，再应用 |
| 已启用，但已停止或启动失败 | 提交修订并尝试启动。启动失败时返回 `failed`，修订保留，修改 Pending 后可以再次应用 |
| 已停用 | 提交修订，保持停止，返回 `state=applied`、`mode=none`，下次启用时使用 |
| 正在启动、重载、唤醒或退出 | 返回 412，等操作完成后再应用 |

### 不支持热更新的旧组件

组件的 SDK 没有配置准备服务时，Core 改用重启的方式生效，返回 `mode=restart` 和实际生效的修订号，并记录一条 INFO 日志说明原因。操作从 `preparing` 直接进入 `restarting`。准备阶段的其他错误仍判为失败。

## 应用状态与结果核对

```text
preparing → prepared → applying 或 restarting → applied
```

| 状态 | 含义 |
| --- | --- |
| `applied` | 已生效 |
| `failed` | 确定没有生效，或启动失败 |
| `unknown` | 没有收到组件的确认，需要核对 |

- **重试**：用同一个 `operation_id` 重复提交，返回原操作的结果。同一标识搭配不同的基线返回 412。
- **没有收到响应**：用 `GET /config/operations/{operation_id}` 查询。Core 会向原来的 Session 核对；原 Session 已经结束时，结果保持 `unknown`。组件从已确认的修订恢复后，可以提交新的应用。
- **同一 Session 还有未完成的操作**：保存草稿和新的应用会被拒绝，返回 412。Core 每次写入前都会先核对这些操作。
- **请求被取消**：组件已确认热更新时，Core 继续提交修订并同步文件。
- **错误详情**：响应中的原因已脱敏，完整错误保存在操作记录中，确定失败时还会写入 WARN 日志。

开发组件提交时同步编辑文件。文件同步失败会保留错误，并阻止用旧文件启动。

## 组件写回自己的配置

SDK 的 [`UpdateConfig`](https://alonabot.github.io/docs/advanced/config#update-config) 通过 [`core.config.patch`](../../../../contracts/proto/alonabot/v1/config.proto) 提交补丁和基础修订号。Core 从 Session 取得组件身份，只允许组件写入自己的配置。

- `UpdateConfig()` 写入基础配置，请求使用 `schema_version` 1。基础配置只支持热更新，修订过期、存在 Pending 或管理操作冲突时返回 `FAILED_PRECONDITION`。
- `UpdateConfig("news")` 中的字符串是方案 ID。`UpdateConfig(ctx)` 使用当前组件在该请求中绑定的方案。指定非默认方案时请求使用 `schema_version` 2，旧 Core 会拒绝请求，避免忽略方案 ID 后误写基础配置。
- 混合补丁先写基础配置，再把标有 `"profile": true` 的字段写入方案。仅写方案时，响应返回原有的基础修订号。
- 对命名方案调用 `Reset("server")` 时，Core 递归重置子字段。标有 `"profile": true` 的字段清除该方案的覆盖，重新继承原来的基础值。全局字段恢复 Schema 默认值，影响所有会话。若 `server` 本身标有 `"profile": true`，则只清除该方案的整个对象覆盖。
- 文件同步、方案写入或推送失败时，已提交的部分仍然生效。版本 1 的响应会随错误返回基础修订号和已提交字段路径，SDK 调用方可通过 `config.SyncError` 的 `Revision` 和 `ChangedPaths` 核对结果。
- 传入 `ctx` 时，SDK 会传递取消信号。组件已确认热更新后，即使原请求取消，Core 仍会完成提交。

## 修订与回滚

配置的修订号独立于程序代次。普通重启、重新启用、休眠唤醒和 Core 恢复都使用当前确认的修订，不会使用 Pending。

回滚恢复目标代次**最初提交**的配置与数据。例如代次 G1 首次使用配置 A，热更新为 B，再被 G2 替换；回滚到 G1 会恢复 A。

[配置文件](../conversations/profiles.md)的覆盖保存后立即生效。基础配置变化时重新合并全部有效覆盖，处理中的调用继续使用原来的配置。

## 配置校正与清理

组件启动或应用配置时，SDK 先执行 `OnConfigLoad(ctx, raw)`，再补缺省值，并把无效的值校正为有效值。校正记录在 `corrections` 中，没有声明的键在 `unknown` 中。准备阶段的期限见[Session 与调用](../../protocol/session.md#阶段预算)。

`POST /config/prune` 从生效配置中删除没有声明的键，**用结果替换现有的 Pending**。随后调用 `/config/apply` 生效，或用 `/reload` 创建新代次。

开发组件的清理顺序相同：重载时更新编辑文件，启动成功后清除 Pending，之后的重启保持清理结果。

## 字段候选项

声明了 `options_from` 的字段由 Core 提供候选项。

| 端点 | 作用 |
| --- | --- |
| `GET /api/v1/plugins/{id}/config/options?path=&q=` | 按关键字查询组件配置字段的候选项 |
| `GET /api/v1/instances/{id}/options?path=&q=` | 同上，用于 Adapter 实例配置 |
| `GET /api/v1/core/options/{source}?q=&filter[<键>]=` | 直接查询内置来源 |

- 响应为 `{"options":[{"value","label","description"}],"more":false}`，`more` 表示还有更多结果。每页数量由 `OPTIONS_PAGE` 决定。
- 在路径后加 `/resolve` 并用 `POST` 发送 `{"path":"…","values":["…"]}`，可以查询已保存的值对应的名称。
- 内置来源有 `core.adapter_instances`（可按 `adapter_id` 筛选）和 `core.chats`（可按 `chat_type`、`adapter_id` 筛选）。其他来源由组件提供，组件未运行时返回 503。

## 批量读取翻译与表单

`GET /api/v1/plugins/resources` 返回全部未卸载组件的表单与翻译，不含配置值、秘密和运行状态。`plugins` 按组件 ID 索引：

```json
{
  "plugins": {
    "demo": {
      "i18n": {"en-US":{"name":{"hint":"Display name"}}},
      "messages": {"en-US":{"hello":"Hello","bye":"Bye"},"zh-CN":{"hello":"你好"}},
      "config_schema": {"name":{"type":"string"}},
      "instance_schema": null
    }
  }
}
```

| 字段 | 说明 |
| --- | --- |
| `i18n`、`messages` | 各语言文件中 `config` 与 `messages` 的原文。缺少对应内容的语言不会出现，没有翻译时为 `{}` |
| `config_schema` | 与[读取配置](#读取配置)的 `schema` 相同，没有配置时为 `null` |
| `instance_schema` | Adapter 的[实例配置](../conversations/adapter-instances.md#实例配置)表单，其他组件为 `null` |
| `error` | 读取这个组件失败的原因，已脱敏。此时两个映射为 `{}`，两个表单为 `null` |

客户端自行选择语言，并用英文补齐缺少的内容，响应与 `Accept-Language` 无关。单个组件失败不影响其他组件。缓存方式与[读取配置](#读取配置)相同。

## 组件翻译

`GET /api/v1/plugins/{id}/i18n` 按 `Accept-Language` 返回一种语言。发送 `Accept-Language: zh-CN` 时：

```json
{"locale":"zh-CN","config":{"name":{"hint":"显示名称"}},"messages":{"hello":"你好，{name}！"}}
```

- Core 按偏好顺序匹配完整标签或同一语种，都不匹配时使用 `en-US`。`locale` 是实际选中的语言。
- `messages` 缺少的键用 `en-US` 逐个补齐。`config` 只有在整个缺失时才换用英文。
- 静态 WebUI 也可以读取。没有翻译时返回 `{"locale":"en-US","config":{},"messages":{}}`，组件不存在时返回 404。
- 缓存方式与[读取配置](#读取配置)相同，另带 `Vary: Accept-Language`。
