# Core 设置

本页说明 `core_config.json` 的读取、校正、环境变量展开、写回与命令行覆盖，面向部署 Core 与维护设置代码的贡献者。
更新时机：设置文件的读取、校正、写回规则或命令行覆盖变化时。

`run` 取得 core.lock 后读取 `<data_dir>/core_config.json`，Core 设置统一从这个 JSON 对象读取；文件不存在时以 0600 权限写入缺省内容。JSON 语法、重复键或根节点错误时，以 usage 退出码报告键路径与行列号。未知键保留并忽略，类型或取值错误在运行副本中校正，记录路径与原因。

键与缺省值见 [`internal/core/settings`](../../../internal/core/settings)；`base_url` 缺省为 `http://127.0.0.1:7650`，管理入口与插件路由共用这个地址，见[HTTP 入口与路由](http-entry.md)。

`admins`、`command_prefixes`、`reply`、`default_locale`、`log.sources` 与 `adapters` 已支持解析与保存；`command_prefixes_by_instance` 按未知键保留原文并忽略，管理员 prune 时清理。

按账号区分前缀时，为该实例指定缺省配置文件，再经平台 API 保存前缀覆盖。本地 `run` 按监听、日志、代理与 Base URL 装配。

## 环境变量与文件写回

整个字符串值写成 `${NAME}` 时，读取时展开环境变量；NAME 由 `A-Z`、`a-z`、数字与下划线组成，首字符为字母或下划线。变量缺失时该值按不合法处理，恢复为缺省值并记校正记录。

`(*settings.File).Update` 在未展开的文档上编辑，校验后以 0600 临时文件替换原文件，保留其他键的顺序与 `${...}` 写法，新键追加到所在对象末尾；写回使用两个空格缩进并以换行结束。文件没有格式版本：不是合法 JSON 对象时拒绝启动，其中不合法的值按配置 schema 校正，不改写文件。

## Core 设置的校正

Core 设置的记录由 `GET /api/v2/core/settings/corrections` 读取，清理由 `POST /api/v2/core/settings/prune` 写回。插件配置与 Adapter 实例配置的校正分别见[组件配置更新](config-updates.md#配置校正与清理)与[Adapter 实例](adapter-instances.md#实例配置)。

## 设置生效与命令行覆盖

部署运行中，手改设置后重启 Core 生效；[开发运行](../../agent/development/local-run.md#开发运行与热部署)按变化刷新设置与开发实例，监听地址等启动时装配的设置仍需重启 Core。`--listen`、`--log-level`、`--log-format` 只在命令行显式给出时覆盖设置，只对本次运行有效，文件内容保持不变：
```fish
alonabot run --data-dir ./data --listen 127.0.0.1:8080
```

## 相关设置

- 监听、Host 与容器：[HTTP 入口与路由](http-entry.md)
- 管理令牌：[管理认证](authentication.md)
- 出站代理：[出站代理](network-proxy.md)
- Go 下载与模块代理：[源码构建](source-build.md#go-下载与模块代理)
- GitHub 镜像：[组件下载镜像](mirrors.md)
- 渲染服务：[渲染服务设置](render-settings.md)
- 调优参数：[调优参数](tuning.md)
- 日志级别与正文开关：[日志摘要与详情](logs.md)
- 消息归档：[消息归档策略](message-history.md)
- 休眠：[插件休眠](hibernation.md)
