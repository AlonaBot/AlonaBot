# 旧组件缺少配置热更新服务

本页记录这次配置应用失败的经过、漏检原因与现行防护，供修复同类问题或审查相关改动时对照。
更新时机：同类问题再次发生，或防护方式改变时。

## 摘要

升级 Core 后，给用旧 SDK 构建的组件应用配置会失败，Core 日志里没有失败原因。

## 发生了什么

[#358](https://github.com/AlonaBot/AlonaBot/pull/358) 让 Core 对已激活的组件直接调用 `sdk.config.prepare`。旧 SDK 没有登记该服务，返回 `ERROR_CODE_NOT_FOUND: handler route not found`。配置操作随即失败，Core 当时只记录操作结果，未写失败日志。见 [#366](https://github.com/AlonaBot/AlonaBot/pull/366) 的复现和修复。

## 为什么没拦住

`TestConfigApply` 用同一变更里的 SDK 构建测试组件，组件已登记准备服务。用例没有覆盖新 Core 搭配已发布旧组件的情况。

## 现在靠什么防住

`sdk.config.prepare` 返回 `ERROR_CODE_NOT_FOUND` 时，Core 保存待应用配置，按原有流程重载组件，并记录 INFO。准备服务返回其他错误时，配置操作失败并记录 WARN。#366 在本地验证了缺失服务时的行为。见[组件配置更新](../reference/management/config-updates.md)。

## 教训

同一分支构建的测试组件总是最新的，测不出新 Core 搭配旧组件的问题。规则见[版本与兼容性](../standards/compatibility.md#版本与兼容性)。
