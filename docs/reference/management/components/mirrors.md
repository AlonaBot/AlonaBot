# 组件下载镜像

本页说明 GitHub API 基址与归档下载前缀的设置、CLI 单次覆盖、管理端点、摘要校验与下载限制，面向在受限网络中安装组件的管理员。
更新时机：镜像设置字段、校验规则或下载限制变化时。

Core 的 `core_config.json` 可独立保存 GitHub API 基址与归档下载前缀，WebUI 的「设置 → 组件下载」读写同一份设置。保存后对下一次安装或更新生效。

```json
{
  "github_api_base": "",
  "github_download_prefix": "https://proxy.example/",
  "github_token": "${GITHUB_TOKEN}"
}
```

## 镜像地址

`github_api_base`、`github_download_prefix` 和 `github_token` 的缺省值均为空。API 使用 `https://api.github.com`，归档使用原始资产 URL。读取公开仓库只需令牌本身，不需要额外 GitHub 权限。

下载地址严格按「前缀 + 原始 URL」拼接，例如 `https://proxy.example/https://github.com/owner/repo/releases/download/v1.0.0/package.tar.gz`；填写前缀时保留所需的末尾斜线。两个地址及重定向均使用 HTTPS。

API 基址可含路径，须省略查询参数；两个地址均省略用户凭据与 fragment。下载前缀允许查询参数形式，例如 `https://proxy.example/?url=`。Core 只在向 `https://api.github.com`（默认端口或显式 `443`）查询发布信息时发送令牌。显式配置或单次指定官方地址同样生效。其他主机、非标准端口和归档下载均不携带令牌，跨主机重定向会移除令牌。

## 归档摘要校验

从 Release 安装和更新时，Core 使用 Release API 返回的 SHA-256 摘要核验归档。`github_api_base` 决定摘要的信任根，只应填可信的 GitHub API 反向代理。旧资产缺少摘要时，清空下载前缀再试；直连原资产会校验大小并记一条警告。从源码安装不访问 GitHub API，只使用下载前缀，见[源码构建](source-build.md)。GitHub 令牌用于公开仓库 API 读取，不支持借此安装私有仓库。

## CLI 单次覆盖

CLI 可逐字段覆盖本次操作，覆盖值保留在当前请求中：

```fish
alonabot plugin install --source AlonaBot/alonabot-agent --github-api-base https://api-mirror.example --github-download-prefix https://proxy.example/ --yes
alonabot plugin update alonabot-agent-official --github-api-base https://api-mirror.example --github-download-prefix https://proxy.example/ --yes
# 本次直连归档，API 继续沿用持久设置
alonabot plugin update alonabot-agent-official --github-download-prefix '' --yes
```

## 管理 API 与下载校验

管理 API 使用认证后的 `GET/PUT /api/v1/core/github` 读写三个持久字段。GET 只返回令牌状态，例如 `"github_token":{"$secret_set":true}`，PUT 须同时提供两个地址字符串，省略 `github_token` 保留原值，也可设为 `null` 删除或写入字符串。`POST /api/v1/core/github/token/reveal` 按秘密读取规则返回令牌原文。诊断包始终删除该字段。

安装请求的 `github_api_base`、`github_download_prefix` 可选，更新请求放在 `install` 对象内；省略沿用设置，显式空串恢复对应官方地址。

Core 先核对原始 GitHub Release 与资产的仓库、标签和地址，再转换访问 URL；下载后核对归档摘要、包身份、平台、版本与 build-info。错误及诊断设置省略下载前缀的查询串，跨主机重定向移除 `Referer`。Release 资产下载无自动重试或地址回退。

`GET /api/v1/core/github/release?source=owner/repo` 查询最新发布。成功结果和 404 结果缓存 10 分钟，相同查询并发时合并上游请求，`refresh=true` 强制刷新。刷新失败时本次请求返回错误，后续普通查询仍可使用有效期内的旧结果。安装、组件更新和 Core 更新始终实时查询。

GitHub 主限额或次级限额触发后，Core 按 API 主机和令牌分别记录恢复时间。恢复前，同一组合暂停向上游发起请求。单仓库发布预览、组件安装和组件更新返回 429 与 `GITHUB_RATE_LIMITED`，`retry_at` 为 RFC3339 格式的 UTC 时间。携带令牌的请求收到 401 时，Core 返回 412 与 `GITHUB_TOKEN_INVALID`。Core 自更新在后台查询发布信息，失败原因写入更新状态的 `error` 字段。

## 批量查询最新版本

组件页调用一次 `GET /api/v1/core/github/releases` 即可取得已安装组件的最新版本，无需传入仓库列表。Core 按安装顺序读取一次安装列表，跳过已卸载组件、开发组件及非 GitHub 来源。仓库名按大小写不敏感的方式去重，响应键保留首次出现的写法，按字典序输出。没有符合条件的仓库时返回 `{"releases":{}}`。

```json
{
  "releases": {
    "owner/other": {"error": {"code": "NOT_FOUND", "safe_message": "GitHub release not found"}},
    "owner/repo": {"version": "1.2.3", "release_url": "https://github.com/owner/repo/releases/tag/v1.2.3", "fetched_at": "2026-12-25T10:00:00Z"}
  }
}
```

安装列表读取成功即返回 HTTP 200。单个仓库失败时，`error` 与单仓库查询的错误体一致，限流时包含 `retry_at`。发布说明正文按需从单仓库接口读取。响应带 `Cache-Control: no-store`。

批量查询与单仓库查询共用 10 分钟缓存、并发合并和限流记录。GitHub 没有支持匿名批量查询多个仓库最新发布的接口，因此 Core 会并发请求各个未命中缓存的仓库。`refresh=true` 对每个仓库跳过缓存，仍遵守限流恢复时间。

## 下载限制

`INSTALL_DOWNLOAD_TIMEOUT` 限制每个 GitHub 请求的时长，覆盖重定向和响应体读取。

`INSTALL_MAX_RELEASE_JSON` 限制 GitHub API 响应的大小。

`INSTALL_MAX_ARCHIVE` 同时限制 Release 资产与源码 tarball。

`INSTALL_MAX_HTTP_ERROR` 限制非 200 响应体保留的前缀长度。缺省值与生效值用 `alonabot tune list` 查看，覆盖方式见[调优参数](../access/tuning.md)。

## 商店与直接安装

商店的索引发现与收录检查仍使用所选源的 GitHub 索引及展示快照，其独立抓取规则见[组件商店](component-store.md)；首次浏览商店需要索引源可达。按仓库直接安装、已安装组件的更新检查及确认预览直接调用 Core，随后安装或更新也使用同一份镜像设置。
