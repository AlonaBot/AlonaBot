# 组件配置更新

普通配置页先保存 Pending，再应用；模型页保存后自动应用。开发来源的新客户端保存时自动走同一应用流程，响应的 `operation` 提供应用结果。

## 编辑基线

配置读取中的 `active` 来自当前确认的生效配置；新编辑同时携带读取到的 `active_generation` 与 `active_revision`，陈旧值返回 409。现有只带 `base_generation` 的入口保留原检查条件。

## 字段比较与重载方式

`plugin_config_schema.json` 的字段可声明 `"reload":"hot"` 或 `"reload":"restart"`，缺省为 `restart`。比较对象是 `OnConfigLoad`、补值与校正后的有效值；Secret 解析后比较，对象忽略键顺序、数字按数值比较、数组保留顺序。

普通对象按变化的子字段判断，列表、字典与模板选择变化按整个字段策略判断，未知键变化要求重启。

无变化返回 `mode=none` 并保持修订与进程；全部变化为 hot 时执行一次回调；混合变化通过既有候选流程重启，完整新配置共同生效。

## 旧 SDK 的重启条件

旧 SDK 组件的 `sdk.config.prepare` 返回 `ERROR_CODE_NOT_FOUND` 时，Core 保存待应用配置并沿用既有重载流程重启组件；新 Session 启动时加载并校正配置，成功后返回 `state=applied`、`mode=restart` 和实际生效修订。

此次操作从 `preparing` 直接进入 `restarting`，Core 记录 INFO 日志说明回退原因；prepare 的其他错误继续判为失败，配置应用确定失败时记录 WARN 日志。

## 生效修订与回滚

生效配置的修订号独立于程序代次。普通 restart、休眠唤醒及 Core 恢复使用当前确认的配置；回滚恢复目标代次最初提交的配置。Profile 保存后即时覆盖，基础配置变更时重建全部有效覆盖视图，在途调用继续使用冻结的配置与基础修订。

## 应用状态与结果核对

应用要求组件已激活。操作状态为 `preparing → prepared → applying/restarting → applied`；确定失败为 `failed`，待核对为 `unknown`。

重复提交同一 `operation_id` 查询原结果；该 ID 的基线保持固定。ACK 丢失后查询原 Session，完整错误保存在操作记录中，管理响应隐藏秘密。原 Session 结束后未知结果继续保留；新 Session 从确认修订恢复后可接受新的应用。显式 `/reload` 继续按原条件创建候选代次。
