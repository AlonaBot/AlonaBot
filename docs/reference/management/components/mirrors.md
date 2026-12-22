# 组件下载镜像

本页说明 GitHub API 基址与归档下载前缀的设置、CLI 单次覆盖、管理端点、摘要校验与下载限制，面向在受限网络中安装组件的管理员。
更新时机：镜像设置字段、校验规则或下载限制变化时。

Core 的 `core_config.json` 可独立保存 GitHub API 基址与归档下载前缀，WebUI 的「设置 → 组件下载」读写同一份设置。保存后对下一次安装或更新生效。

```json
{
  "github_api_base": "https://api-mirror.example",
  "github_download_prefix": "https://proxy.example/"
}
```

## 镜像地址

两个值缺省均为空：API 使用 `https://api.github.com`，归档使用原始资产 URL。

下载地址严格按「前缀 + 原始 URL」拼接，例如 `https://proxy.example/https://github.com/owner/repo/releases/download/v1.0.0/package.tar.gz`；填写前缀时保留所需的末尾斜线。两个地址及重定向均使用 HTTPS。

API 基址可含路径，须省略查询参数；两个地址均省略用户凭据与 fragment。下载前缀允许查询参数形式，例如 `https://proxy.example/?url=`。

## 归档摘要校验

从 Release 安装和更新时，Core 使用 Release API 返回的 SHA-256 摘要核验归档。`github_api_base` 决定摘要的信任根，只应填可信的 GitHub API 反向代理。旧资产缺少摘要时，清空下载前缀再试；直连原资产会校验大小并记一条警告。从源码安装不访问 GitHub API，只使用下载前缀，见[源码构建](source-build.md)。

## CLI 单次覆盖

CLI 可逐字段覆盖本次操作，覆盖值保留在当前请求中：

```fish
alonabot plugin install --source AlonaBot/alonabot-agent --github-api-base https://api-mirror.example --github-download-prefix https://proxy.example/ --yes
alonabot plugin update alonabot-agent-official --github-api-base https://api-mirror.example --github-download-prefix https://proxy.example/ --yes
# 本次直连归档，API 继续沿用持久设置
alonabot plugin update alonabot-agent-official --github-download-prefix '' --yes
```

## 管理 API 与下载校验

管理 API 使用认证后的 `GET/PUT /api/v2/core/github` 读写两个持久字段，PUT 须同时提供两个字符串。安装请求的 `github_api_base`、`github_download_prefix` 可选，更新请求放在 `install` 对象内；省略沿用设置，显式空串恢复对应官方地址。

Core 先核对原始 GitHub Release 与资产的仓库、标签和地址，再转换访问 URL；下载后核对归档摘要、包身份、平台、版本与 build-info。错误及诊断设置省略下载前缀的查询串，跨主机重定向移除 `Referer`。Release 资产下载无自动重试或地址回退。

## 下载限制

`INSTALL_DOWNLOAD_TIMEOUT` 限制每个 GitHub 请求的时长，覆盖重定向和响应体读取。

`INSTALL_MAX_RELEASE_JSON` 限制 GitHub API 响应的大小。

`INSTALL_MAX_ARCHIVE` 同时限制 Release 资产与源码 tarball。

`INSTALL_MAX_HTTP_ERROR` 限制非 200 响应体保留的前缀长度。缺省值与生效值用 `alonabot tune list` 查看，覆盖方式见[调优参数](../access/tuning.md)。

## 商店与直接安装

商店的索引发现与收录检查仍使用所选源的 GitHub 索引及展示快照，其独立抓取规则见[组件商店](component-store.md)；首次浏览商店需要索引源可达。按仓库直接安装、已安装组件的更新检查及确认预览直接调用 Core，随后安装或更新也使用同一份镜像设置。
