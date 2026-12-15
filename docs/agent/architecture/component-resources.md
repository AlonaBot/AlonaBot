# 组件资源校验

本页说明组件包中配置示例图片与 changelog 在构建、安装和管理读取各阶段由哪个模块校验与提供，面向修改资源扫描或包资源端点的贡献者。
更新时机：资源校验的阶段、所有者或读取端点变化时。

SDK 侧的组件资源见[普通 Go 构建的组件资源](https://alonabot.github.io/docs/tutorial/embedded#普通-go-构建的组件资源)。

## 配置示例图片

配置回复示例沿用现有依赖方向：`contracts/configschema` 检查示例、字段引用与翻译的对应关系，并通过 `Schema.ExampleImages()` 返回去重排序的图片路径；`contracts/i18n` 检查通用词典中示例覆盖的结构与文案类型。`internal/pluginkit` 校验两种配置 schema 引用的图片并收集到资源快照，`internal/core/packages` 在安装和更新时复核。`internal/core/manage` 按 Active 代次的已提交 Journal 选包，只通过认证后的 GET/HEAD 提供包中 `plugin_config_schema.json` 引用的图片。

## 组件 changelog

组件 changelog由 `internal/pluginkit` 在 `check`、`build`、`pack` 的资源扫描中校验，`pack` 保留文件原文；`internal/core/packages` 在安装包解压后复核。`internal/core/manage` 通过 `GET /api/v2/packages/{id}/changelog` 读取当前安装包，通过 `GET /api/v2/core/changelog` 读取由 `changelog/v<SemVer>/{en,zh-CN}.md` 生成并编入 Core 的 `changelog_core.go`。

## 普通构建的 Assets 目录

普通 Go 构建的组件通过 `component.Metadata.Assets` 提供资源时，Core 在组件数据目录内刷新带所有权标记的资源目录，`component.PackageDir(ctx)/assets` 指向本次启动的文件。Assets 只接受普通文件和目录；独立运行的 Bot 不经 Core 释放 Assets。
