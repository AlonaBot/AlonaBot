# 组件商店

本页说明官方 WebUI 后台的组件商店索引、读取线路、检索排序、快照缓存、收录检查与远端请求上限，面向 WebUI 维护者与商店源维护者。
更新时机：商店路由、索引格式、缓存规则或安全上限变化时。

商店由官方 WebUI 的后台提供，代码在 WebUI 仓库的 [`internal/catalog`](https://github.com/AlonaBot/alonabot-webui/tree/main/internal/catalog)。本页的路由都相对于 `/plugins/alonabot-webui-admin`，使用管理认证，响应不缓存。

商店只负责查找组件，安装与更新仍调用 Core 的[管理 API](installation.md)。

## 索引来源

商店源是一个 GitHub 仓库，缺省为 `AlonaBot/plugin-store`。仓库中有两份索引：

| 文件 | 内容 |
| --- | --- |
| 默认分支的 `index.json` | 维护者审核后收录的仓库、角色与标签，见[索引格式](https://github.com/AlonaBot/plugin-store/blob/main/docs/index-format.md) |
| `index` 分支的 `search.json` | 由仓库 CI 生成的检索快照，包含组件的展示信息 |

WebUI 只读取 `search.json`，不逐个访问 GitHub API，也不下载归档。它只接受版本 2 的快照，并忽略：

- 仓库名或角色不合法、没有组件 ID 的条目。
- 不在 `https://raw.githubusercontent.com/<组件仓库>/` 下的图标，条目本身保留。

源列表保存在浏览器中。用户清空列表后保持为空，不会恢复缺省源。

## 查询商店

`GET /store`，例如：

```text
/store?source=AlonaBot/plugin-store&mirror=auto&role=plugin&q=&sort=stars&offset=0&limit=9&refresh=false
```

| 参数 | 说明 |
| --- | --- |
| `source` | 必填，`owner/repo` |
| `offset`、`limit` | 必填，`offset` 不小于 0，`limit` 大于 0 |
| `mirror` | [读取线路](#读取线路)，缺省 `auto` |
| `role` | `plugin`、`adapter`、`agent` 或 `webui`，省略时不筛选 |
| `q` | 搜索词，在名称、说明、仓库、作者与标签中查找，不区分大小写 |
| `tag` | 标签，可以重复，条目必须包含全部标签。不区分大小写，忽略开头的 `#` |
| `sort` | `stars`（缺省）按星标从多到少，星标未知的排在最后；`name` 按名称升序 |
| `refresh` | `true`（缺省）重新读取快照，`false` 使用[缓存](#快照缓存) |

参数无效时返回 400 / `INVALID_ARGUMENT`。

### 响应

| 字段 | 说明 |
| --- | --- |
| `source`、`fetched_at` | 商店源与快照的读取时间 |
| `stale`、`error` | 本次刷新是否失败，以及失败原因 |
| `items` | 当前页的条目 |
| `total` | 应用全部筛选后的条目数 |
| `counts` | 按搜索词和标签筛选后，全部（`all`）与各角色的条目数，不受 `role` 影响 |

每个条目包含 `repo`、`role`、`tags`、`id`、`name`、`version`，以及可选的 `adapter_id`、`description`、`author`、`stars` 和 `icon_url`。没有 `stars` 表示未知，与 0 不同。

### 读取线路

| `mirror` | 读取地址 |
| --- | --- |
| `auto` | 同时请求以下两个地址，采用先成功的结果 |
| `github` | `https://raw.githubusercontent.com/<source>/index/search.json` |
| `jsdelivr` | `https://cdn.jsdelivr.net/gh/<source>@index/search.json` |
| HTTPS 地址 | 作为前缀拼在 GitHub 地址之前，不能带查询参数、用户凭据或 fragment |

### 快照缓存

WebUI 把每个源最近一次成功读取的快照保存在自己的 SQLite 中。

- **`refresh=true`**：重新读取，成功后替换缓存。失败时返回缓存，`stale` 为 `true`，`fetched_at` 保持原来的时间，`error` 是完整的错误。
- **`refresh=false`**：直接在缓存上搜索、排序和分页，不访问网络。没有缓存时读取一次。
- **没有缓存且读取失败**：返回 500 / `INTERNAL`；源仓库没有 `search.json` 时返回 404 / `SOURCE_INDEX_MISSING`。

进入商店、切换源或线路和手动刷新时，页面使用 `true`；搜索、筛选、排序与翻页使用 `false`。每页显示九项，改变筛选或排序后回到第一页。

## 安装推荐的 Adapter

安装插件时，WebUI 根据它的[适配器推荐](installation.md#运行平台与适配器推荐)查找对应平台的 Adapter：

1. 先查找本机已安装的 Adapter，包括已停用的和自行开发的。
2. 本机没有时，在全部商店源中查找 `role` 为 `adapter` 且 `adapter_id` 相同的条目，按仓库去重。
3. 用户勾选候选后，通过[安装预览](installation.md#安装预览)核对归档的角色、平台、来源和版本。

旧快照中的条目可能没有 `adapter_id`，这样的 Adapter 需要手动安装。

## 查看新版本

组件页用[批量查询](mirrors.md#批量查询最新版本)取得已安装组件的最新版本，需要查看发布说明时再查询单个仓库。这两个端点都由 Core 提供，使用 Core 的 GitHub 设置。

- 没有发布的仓库返回 404 / `NOT_FOUND`，WebUI 显示为没有新版本。
- 发布说明中只允许 HTTP、HTTPS 与 `mailto` 链接，HTML 按文本显示。
- 更新前的说明取自组件绑定的来源，更新后的说明取自安装包内的更新日志。已读版本只记录到实际显示过的版本。

## 申请收录

### 收录检查

`GET /store/check?repo=owner/repo` 检查仓库最新的 Release，不改动缓存。它核对以下内容：

- 仓库、Release 与归档的地址，版本标签是否为 SemVer。
- 归档的名称和大小。有多个平台归档时，只检查第一个。
- 包内清单的组件 ID、版本与来源。

成功时返回 `repo`、`role`、`id`、`name`、`version`、`release_url`、`warnings`，以及可选的 `description` 和 `author`。`repo` 采用清单中的大小写，`warnings` 是清单警告，没有时为空数组。

仓库没有 Release 时返回 404 / `NO_RELEASE`，其他失败返回 500 / `INTERNAL` 与实际错误。平台、构建信息、资源和归档完整性由 Core 在安装预检时检查。

### 提交申请

检查通过后，用户填写标签，WebUI 在浏览器中打开源仓库的 `issues/new` 页面，用 `submit-plugin.yml` 模板预填 `repo`、`role`、`tags` 和 `release_url`。申请由用户在 GitHub 上提交。

## 远端请求与安全上限

每个远端请求的期限为 20 秒，包括读取响应体。用户取消刷新时，请求随之取消。收录检查只访问 GitHub 的 API 与 Release 归档地址，每次重定向都会重新检查地址。

| 对象 | 上限 |
| --- | --- |
| 商店快照 | 32 MiB |
| GitHub API 响应 | 1 MiB |
| 归档 | 64 MiB |
| 每轮展开的总大小，最多两轮 | 256 MiB |
| 归档中的单个文件 | 128 MiB |
| 每轮展开的条目数 | 2,048 |
| 清单 | 256 KiB |
| 图标 | 1 MiB |

超过上限时返回 `exceeds … bytes` 或 `exceeds … entries` 错误。
