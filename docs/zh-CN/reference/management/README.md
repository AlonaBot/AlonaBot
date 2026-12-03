# Core 管理 API 与运行机制

[English](../../../en/reference/management/README.md)

本文面向 WebUI、CLI 与组件开发者及 Core 贡献者，说明管理端点、认证、设置语义、安装与源码构建、休眠、下载镜像和日志。安装、运行与日常管理机器人见[用户文档](https://alonabot.github.io/docs/usage/install)。源码开发见[开发指南](../../development/README.md)，构建发行物见[发行维护](../../../releasing.md)。

## 本目录

- [Core 设置与 HTTP 入口](settings.md)：Core 设置文件、HTTP 入口与日志设置
- [组件配置更新](config-updates.md)：组件配置的保存、应用与修订
- [管理 API](api.md)：管理 API 的认证、端点与错误
- [组件安装](install.md)：组件安装、更新、来源与启停
- [组件下载镜像](mirrors.md)：GitHub API 基址与归档下载镜像
- [插件休眠](hibernation.md)：插件休眠的条件、策略与唤醒
- [日志摘要与详情](logs.md)：日志正文、摘要与详情
