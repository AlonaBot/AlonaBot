# 组件配置更新

本页说明插件配置的读取、Pending 编辑、校正清理、应用方式与操作状态，面向管理客户端作者与维护配置流程的贡献者。
更新时机：配置端点、编辑基线、重载判定或应用状态变化时。

普通配置页先保存 Pending，再应用；模型页保存后自动应用。开发来源的新客户端保存时自动走同一应用流程，响应的 `operation` 提供应用结果。

## 配置端点

### Active 配置

`GET /api/v1/plugins/{id}/config`，查看 `active_revision`、`corrections` 与 `unknown`

### 编辑 Pending

`PUT`/`PATCH /api/v1/plugins/{id}/config/pending`，带 `base_generation`、新客户端的 `base_revision` 和完整 `config` 或 RFC 7396 `patch`；`DELETE` 丢弃 Pending。

Pending 编辑要求当前 `base_generation`，陈旧编辑为 409。读取时秘密用 `{"$secret_set":true}` 遮盖；只在需要修改处提交新明文，勿提交掩码或 Core 秘密引用。读取原值见[查看已保存的秘密](../access/settings.md#查看已保存的秘密)。

尚未启用过的组件以空 `base_generation` 和修订号 0 编辑，首次启用时使用这份 Pending。没有 Pending 时读取编辑文件 `config.json`。

省略的秘密按位置沿用旧值。`template` 与 `template_list` 的同一位置换成其他模板时，不沿用旧模板的秘密。

### 导入与应用

`POST /api/v1/plugins/{id}/config/import` 将编辑文件导入 Pending。

`POST /api/v1/plugins/{id}/reload` 准备并提交，代次行为见[组件安装](installation.md#代次)。

### 配置应用

`POST /api/v1/plugins/{id}/config/apply`，带唯一 `operation_id`、`base_generation`、`base_revision`；返回 `state`、`mode`、`revision`、`changed_paths` 与可选 `error_message`

### 配置操作查询

`GET /api/v1/plugins/{id}/config/operations/{operation_id}`，核对原操作的实际结果。

## 配置校正与清理

插件由 SDK 先执行 `OnConfigLoad(ctx, raw)`，再补值与校正；`GET /api/v1/plugins/{id}/config` 返回 Active 的 `corrections` 和 `unknown`。准备阶段的期限见[Session 与调用](../../protocol/session.md#阶段预算)。

`POST /api/v1/plugins/{id}/config/prune` 从 Active 删除无效键并保存为 Pending，随后调用配置 apply 生效，或显式 reload 创建新代次。

开发组件也按此顺序清理：reload 时原子更新其编辑文件，成功启动后清除 Pending；之后的 restart 保持清理结果。

## 编辑基线

配置读取中的 `active` 来自当前确认的生效配置。组件首次启用前 `active_generation` 为空，`active` 与 `pending` 返回补齐缺省值的配置，此时保存 Pending 即可，首次启用会使用它；新编辑同时携带读取到的 `active_generation` 与 `active_revision`，陈旧值返回 409。只带 `base_generation` 的入口按代次检查。

## 字段比较与重载方式

`plugin_config_schema.json` 的字段可声明 `"reload":"hot"` 或 `"reload":"restart"`，缺省为 `restart`。比较对象是 `OnConfigLoad`、补值与校正后的有效值；Secret 解析后比较，对象忽略键顺序、数字按数值比较、数组保留顺序。

普通对象按变化的子字段判断，列表、字典与模板选择变化按整个字段策略判断，未知键变化要求重启。

无变化返回 `mode=none` 并保持修订与进程；全部变化为 hot 时在当前 Session 内一次发布基础配置、Profile 视图和基础修订并执行一次回调，在途 Context 保留原快照；混合变化通过既有候选流程重启，完整新配置共同生效。

## 不支持配置准备的 SDK

组件 SDK 的 `sdk.config.prepare` 返回 `ERROR_CODE_NOT_FOUND` 时，Core 保存待应用配置并沿用既有重载流程重启组件；新 Session 启动时加载并校正配置，成功后返回 `state=applied`、`mode=restart` 和实际生效修订。

此次操作从 `preparing` 直接进入 `restarting`，Core 记录 INFO 日志说明回退原因；prepare 的其他错误继续判为失败，配置应用确定失败时记录 WARN 日志。

## 生效修订与回滚

生效配置的修订号独立于程序代次。普通 restart、休眠唤醒及 Core 恢复使用当前确认的配置；回滚恢复目标代次最初提交的配置与数据：G1 首次使用 A、热更新为 B、再由 G2 替换后，回滚 G1 恢复 A。Profile 保存后即时覆盖，基础配置变更时重建全部有效覆盖视图，在途调用继续使用冻结的配置与基础修订。

## 应用状态与结果核对

运行中的组件按原流程应用，休眠中的组件会先按原代次唤醒。已启用但没有运行槽、已经停止或启动失败的组件，apply 会将 Pending 提交为当前修订并尝试启动。启动成功返回 `applied`，启动失败返回 `failed` 并保留这次修订，后续可以修改 Pending 后再次 apply。已停用的组件提交当前修订后保持停止，返回 `state=applied`、`mode=none`，下次启用使用这份修订。

正在启动、重载、唤醒或退出的组件会返回状态冲突，等待生命周期操作完成后再 apply。普通 restart、重新启用、休眠唤醒和 Core 恢复使用当前确认修订，Pending 由显式 apply 或首次启用流程消费。

操作状态为 `preparing → prepared → applying/restarting → applied`；确定失败为 `failed`，待核对为 `unknown`。重复提交同一 `operation_id` 返回原操作结果，该 ID 的基线保持固定。启动错误会在管理响应中返回脱敏后的原因，完整错误保存在操作记录中。ACK 丢失后查询原 Session，原 Session 结束后未知结果继续保留。新 Session 从确认修订恢复后可接受新的应用。显式 `/reload` 继续按原条件创建候选代次。

开发来源的组件在提交时同步编辑文件。启动失败时已提交的修订仍作为下一次编辑基线，文件同步失败会保留错误并阻止使用旧文件启动。Adapter 与 WebUI 遵循同一套 Pending、修订和操作状态规则。
