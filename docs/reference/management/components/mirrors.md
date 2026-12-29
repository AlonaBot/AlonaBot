# 组件下载镜像

本页说明 GitHub API 基址与归档下载前缀的设置、摘要校验、最新版本查询与下载限制，面向在受限网络中安装组件的管理员。
更新时机：镜像设置字段、校验规则、发布查询或下载限制变化时。

GitHub 的访问地址保存在 `core_config.json` 中，WebUI 的「设置 → 组件下载」读写同一份设置。保存后从下一次安装或更新开始生效。

```json
{
  "github_api_base": "",
  "github_download_prefix": "https://proxy.example/",
  "github_token": "${GITHUB_TOKEN}"
}
```

## 镜像地址

三项设置的缺省值都为空。

| 设置 | 为空时 | 说明 |
| --- | --- | --- |
| `github_api_base` | `https://api.github.com` | 查询发布信息的地址，可以带路径，不能带查询参数 |
| `github_download_prefix` | 直接下载原地址 | 拼在原始下载地址之前，可以是 `https://proxy.example/?url=` 这样的形式 |
| `github_token` | 匿名访问 | 只用于查询公开仓库，不需要额外权限，不能用来安装私有仓库 |

- 下载地址严格按「前缀 + 原始地址」拼接，例如 `https://proxy.example/https://github.com/owner/repo/releases/download/v1.0.0/package.tar.gz`。请保留前缀末尾需要的斜线。
- 两个地址以及它们的重定向都必须使用 HTTPS，地址中不能有用户凭据和 fragment。
- 令牌只发送给 `https://api.github.com`（缺省端口或 443）。其他主机、其他端口和归档下载都不带令牌，跨主机重定向会移除令牌。

## 归档校验

从 Release 安装和更新时，Core 依次检查：

1. Release 与资产的仓库、标签和原始地址。
2. 归档的 SHA-256 摘要。摘要来自 GitHub API，因此**只应把 `github_api_base` 设为可信的反向代理**。
3. 包身份、平台、版本与构建信息。

旧资产可能没有摘要。使用下载前缀时会拒绝这样的归档，清空前缀后重试；直接下载时只核对大小，并记录一条警告。

Release 归档下载不会自动重试，也不会换用其他地址。从源码安装的校验方式不同，见[源码构建](source-build.md#源码下载)。

## CLI 单次覆盖

CLI 可以只为本次操作指定地址，不修改设置：

```fish
alonabot plugin install --source AlonaBot/alonabot-agent --github-api-base https://api-mirror.example --github-download-prefix https://proxy.example/ --yes
alonabot plugin update alonabot-agent-official --github-api-base https://api-mirror.example --github-download-prefix https://proxy.example/ --yes
# 本次直接下载归档，API 仍使用已保存的设置
alonabot plugin update alonabot-agent-official --github-download-prefix '' --yes
```

管理 API 的安装请求也可以带 `github_api_base` 和 `github_download_prefix`，更新请求把它们放在 `install` 对象中。省略时使用已保存的设置，空串表示官方地址。

## 设置端点

| 端点 | 作用 |
| --- | --- |
| `GET /api/v1/core/github` | 读取三项设置，令牌只返回状态，例如 `"github_token":{"$secret_set":true}` |
| `PUT /api/v1/core/github` | 保存设置。两个地址必填；`github_token` 省略时保留原值，`null` 删除 |
| `POST /api/v1/core/github/token/reveal` | 按[秘密读取规则](../access/secrets.md)返回令牌原文 |

诊断包始终删除令牌。错误与诊断信息中的下载前缀不含查询参数，跨主机重定向会移除 `Referer`。

## 查询最新版本

| 端点 | 作用 |
| --- | --- |
| `GET /api/v1/core/github/release?source=owner/repo` | 查询一个仓库的最新发布，返回 `repo`、`version`、`release_url`、`markdown` 和 `fetched_at` |
| `GET /api/v1/core/github/releases` | 查询全部已安装组件的最新版本 |

两个端点共用同一份缓存：

- 成功结果和「没有发布」的结果缓存 10 分钟，同时发起的相同查询只访问一次 GitHub。
- `refresh=true` 跳过缓存。刷新失败时本次请求返回错误，之后的普通查询仍可使用未过期的旧结果。
- 安装、组件更新和 Core 更新不使用缓存，每次实时查询。

### 批量查询最新版本

批量端点不需要传入仓库列表。Core 跳过已卸载的组件、开发组件和不在 GitHub 的来源，仓库名去重时不区分大小写。没有可查询的仓库时返回 `{"releases":{}}`。

```json
{
  "releases": {
    "owner/other": {"error": {"code": "NOT_FOUND", "safe_message": "GitHub release not found"}},
    "owner/repo": {"version": "1.2.3", "release_url": "https://github.com/owner/repo/releases/tag/v1.2.3", "fetched_at": "2026-12-25T10:00:00Z"}
  }
}
```

- 只要安装列表读取成功就返回 200。单个仓库失败时，它的 `error` 与单仓库查询的错误相同，限流时包含 `retry_at`。
- 发布说明不在这里返回，需要时用单仓库端点读取。
- 响应带 `Cache-Control: no-store`。

Core 会并发请求没有缓存的仓库，因为 GitHub 没有匿名批量查询多个仓库的接口。

### GitHub 限流与令牌失效

触发 GitHub 限流后，Core 按 API 主机和令牌分别记录恢复时间，在此之前不再向 GitHub 发送请求。`refresh=true` 也遵守这个时间。

| 情况 | 发布查询、组件安装与更新的响应 |
| --- | --- |
| 限流 | 429，`code` 为 `GITHUB_RATE_LIMITED`，`retry_at` 为 UTC 恢复时间 |
| 令牌失效 | 412，`code` 为 `GITHUB_TOKEN_INVALID` |

Core 自更新在后台查询发布信息，失败原因写入更新状态的 `error`。

## 下载限制

| 调优参数 | 限制对象 |
| --- | --- |
| `INSTALL_DOWNLOAD_TIMEOUT` | 每个 GitHub 请求的时长，包括重定向和读取响应体 |
| `INSTALL_MAX_RELEASE_JSON` | GitHub API 响应的大小 |
| `INSTALL_MAX_ARCHIVE` | Release 归档与源码归档的大小 |
| `INSTALL_MAX_HTTP_ERROR` | 非 200 响应保留的正文长度 |

缺省值与生效值用 `alonabot tune list` 查看，覆盖方式见[调优参数](../access/tuning.md)。

## 与组件商店的关系

[组件商店](component-store.md)自行读取索引和收录检查所需的内容，不使用本页的设置，因此首次浏览商店时必须能访问索引源。

按仓库安装、检查更新和安装预览都由 Core 执行，使用本页的设置。
