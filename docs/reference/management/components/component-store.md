# 组件商店

本页说明官方 WebUI 后台的组件商店索引、读取线路、检索排序、快照缓存、Release 预览、收录检查与远端请求上限，面向 WebUI 维护者与商店源维护者。
更新时机：商店路由、索引格式、缓存规则或安全上限变化时。

官方 WebUI 将自己的数据保存在其受管 SQLite 中。下列后台路由均相对于 `/plugins/alonabot-webui-admin`，沿用管理认证与 CSRF，响应带 `Cache-Control: no-store`。组件安装与更新仍调用 Core 管理 API。

## 商店索引

使用 `GET /store?source=AlonaBot/plugin-store&mirror=auto&role=plugin&q=&sort=stars&offset=0&limit=9&refresh=false`。

商店读取源仓库 `index` 分支上的 `store.json`，这是该仓库 CI 生成的快照（见 [plugin-store README](https://github.com/AlonaBot/plugin-store#readme)），不逐条调用 GitHub API 或下载归档。

适配器条目可带 `adapter_id`。安装插件时，WebUI 先按平台精确匹配本地适配器，包括已停用和自行开发的实现。缺少本地实现时，WebUI 汇总所有已配置商店中 `role` 为 `adapter` 且 `adapter_id` 匹配的条目，按仓库去重。旧快照缺少该字段时仍可手动安装。用户勾选候选后再通过[安装预览](installation.md#安装预览)核对归档的角色、平台、来源和版本。

## 读取线路

`mirror` 选择读取线路：`auto`（缺省）同时请求 `https://raw.githubusercontent.com/<source>/index/store.json` 与 `https://cdn.jsdelivr.net/gh/<source>@index/store.json`，取先成功者。

`github` 或 `jsdelivr` 只用对应地址。

https 地址前缀拼在 raw 地址之前（GitHub 加速服务的用法）；其他值返回 400 / INVALID_ARGUMENT。

## 索引条目与请求参数

仓库或角色不合法的条目被丢弃，非 `data:image/` 的图标被去掉。`source` 必须为 `owner/repo`，显式指定非负 `offset` 与正整数 `limit`；role 为空或 plugin/adapter/agent/webui。

## 商店响应

响应包含 `source`、`fetched_at`、`stale`、`items`、`total` 与 `counts`（all 及四种角色）。items 包含 `repo,role,tags,id,name,version`，可选 `description,author,stars,icon_url`；stars 缺省表示未知，0 保持为 0。

默认源为 `AlonaBot/plugin-store`；源列表在浏览器持久化，主动清空后保持空列表。

## 搜索与排序

搜索对 name、description、repo、author 与空格连接的 tags 做不区分大小写的子串匹配，缺失值按空串处理。counts 在搜索后、role 筛选前计算，total 在角色筛选后计算。

默认或空 `sort=stars` 将已知星标数降序排列，未知值随后；`sort=name` 按名称不区分大小写升序，同值保留索引顺序，其他排序值返回 400 / INVALID_ARGUMENT。WebUI 每页显示九张卡片，搜索、角色或排序变化后回到第一页。

## 刷新与快照

`refresh` 仅接受字面量 `true` 或 `false`，空值也返回 400 / INVALID_ARGUMENT。省略或 true 会刷新并持久化完整成功快照；false 且有成功快照时，在快照上搜索、计数、排序与分页，全程无远端请求；无快照时执行首次抓取。快照读取返回 `stale=false` 和原 `fetched_at`。

进入商店、切换源及支持键盘的手动刷新使用 true，搜索、筛选、排序与分页使用 false。

刷新失败保留成功快照和原时间，返回 `stale=true` 及完整错误；无快照的一般失败返回 500 / INTERNAL，源仓库没有 `store.json` 时返回 404 / SOURCE_INDEX_MISSING。

## Release 预览

组件页可用一次 `GET /api/v1/core/github/releases` [查询已安装组件的最新版本](mirrors.md#批量查询最新版本)。需要查看发布说明时，通过 Core 的 `GET /api/v1/core/github/release?source=owner/repo` 查询，返回 `repo,version,release_url,markdown,fetched_at`。它与安装共用 GitHub 镜像设置、HTTP 客户端及原始仓库和标签校验，查询失败完整脱敏返回。成功结果和没有发布的 404 结果缓存 10 分钟，相同查询并发时合并请求，`refresh=true` 跳过缓存。安装、更新和 Core 更新始终实时读取。

latest Release 的 404 返回 404 / NOT_FOUND，由 WebUI 的 `getLatestRelease` 映射为 null。链接仅允许 HTTP/HTTPS/mailto，HTML 按文本显示。更新预览使用组件绑定来源，更新后说明来自已安装包内 changelog，已读版本只推进到实际展示的版本。

## 收录检查

收录时，`GET /store/check?repo=owner/repo` 读取最新 Release API 及其首个平台归档，保留持久缓存原状；核对仓库、Release 与资产 URL、标签 SemVer、资产名称和长度，以及包内 manifest 的 ID、版本与来源。

返回 `repo,role,id,name,version,release_url`，可选 description/author，及保持顺序的 manifest `warnings`（空数组也返回）。

响应 repo 取已验证 manifest Source 去掉 `github.com/` 后的规范大小写。Core 安装预检继续检查平台、build-info、资源及归档完整性。仅 latest Release 的 404 映射为 NO_RELEASE；坏资产 404 及其他失败返回 500 / INTERNAL，保留实际错误。

## 提交收录申请

源索引为 `{"version":1,"plugins":[{"repo":"owner/repo","role":"plugin","tags":["utility"]}]}`，tags 可省略。

检查后，用户填写标签，用检查所得规范 repo，在浏览器打开源仓库 `issues/new`，携带 `template=submit-plugin.yml` 以及经 URL 编码的 `repo`、`role`、`tags`、`release_url`，由浏览器提交 GitHub Issue。

## 远端请求与安全上限

WebUI 商店每个远端 HTTP 请求的期限为 20 秒，覆盖响应体；串行请求的总耗时可更长，刷新响应调用方取消。`/store/check` 读取 GitHub API 与 Release 归档，初始 URL 与每次重定向均检查 HTTPS 主机和路径。

安全上限为：商店快照 32 MiB（含内联图标）、元数据 1 MiB、归档 64 MiB、每轮展开 256 MiB（最多两轮）、单文件 128 MiB、每轮 2,048 条、保留的 manifest 256 KiB、保留的图标 1 MiB。超限保留 `exceeds ... bytes/entries` 错误并沿用同样的缓存规则。

当前实现见 [WebUI store.go](https://github.com/AlonaBot/alonabot-webui/blob/main/internal/admin/store.go)。
