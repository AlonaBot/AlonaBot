# 包信息与组件页面

本页说明更新日志、组件图标与配置图片、包列表字段以及组件页面加载的端点和规则，面向 WebUI 与管理客户端作者。
更新时机：更新日志端点、包资源端点或组件页面加载规则变化时。

## 更新日志

| 端点 | 内容 |
| --- | --- |
| `GET /api/v1/core/changelog` | Core 的正式版本，不含未发布的内容 |
| `GET /api/v1/packages/{id}/changelog` | 已安装组件的更新日志 |

```json
{"locale": "en-US", "entries": [{"version": "0.1.0", "markdown": "…"}]}
```

- `entries` 按版本从新到旧排列。`version` 不带 `v`，日期未知时省略 `date`，`markdown` 保留原文。
- 按 `Accept-Language` 依次匹配完整标签和同一语种，都不匹配时使用英文。

组件的更新日志来自安装包：

- 单文件 `CHANGELOG.md` 只有 `en-US`，不含 `Unreleased`。
- 目录形式按版本分别选择语言，`locale` 取最新版本实际使用的语言。
- 没有正式版本时返回 `en-US` 与空的 `entries`。未安装的组件和开发组件返回 404。

## 包列表与包内资源

`GET /api/v1/packages` 列出组件。`Name`、`Description` 和 `Author` 取自包内的 `plugin.yaml`，读取不到时省略。

| 端点 | 内容 |
| --- | --- |
| `GET /api/v1/packages/{id}/icon` | 组件图标 |
| `GET /api/v1/packages/{id}/examples/{path}` | 配置说明引用的图片，只提供当前安装包实际引用的文件 |

## 组件页面加载

插件、Adapter 和 Agent 可以在 `plugin.yaml` 中声明静态页面：

```yaml
pages:
  dir: frontend/dist
  items:
    - {id: mcp, title: MCP, icon: icons/mcp.svg, entry: mcp.html}
    - {id: home, title: Home}
```

| 字段 | 规则 |
| --- | --- |
| `dir` | 必填，相对工程根的目录。打包时收录整个目录，只放可供页面读取的静态文件 |
| `items` | 必填，至少一项 |
| `id` | 组件内唯一，匹配 `^[a-z][a-z0-9_-]*$` |
| `title` | 必须含非空白字符 |
| `entry` | 相对 `dir` 的文件，缺省为 `index.html` |
| `icon` | 可选，相对 `dir` 的文件 |

路径用 `/` 分隔，不能是绝对路径，不能含 `.`、`..`、反斜杠和符号链接。

### 页面列表

`GET /api/v1/packages` 在每个组件的 `pages` 中按声明顺序返回 `component_id`、`id`、`title`、`entry` 地址和可选的 `icon` 地址。

- **保存用户的选择**：用组件 ID 和页面 ID，不要保存地址。
- **标题的翻译**：按 `Accept-Language` 匹配，例如 `i18n/zh-CN.json` 中的 `{"pages":{"home":"首页"}}`。没有翻译时使用清单中的标题。

### 页面地址

页面地址形如 `/plugin-pages/{component_id}/{revision}/{file...}`，只支持 `GET` 和 `HEAD`。

- 使用列表给出的完整地址。组件升级或开发资源更新后，重新读取列表。
- 组件休眠时，页面仍可访问。停用或卸载后，页面不再提供。
- 目录和不存在的文件返回 404。

### 认证与沙箱

- 打开页面需要[管理认证](../access/authentication.md)，未认证时返回 401。
- 通过 Cookie 会话读取列表时，得到的地址带有该会话的授权。页面在沙箱中不带 Cookie，也能凭这个地址读取同一组件、同一版本的脚本、样式、图片和字体等子资源，直到会话过期。
- 响应带沙箱 CSP、`nosniff`、对应的 MIME 类型和 `Access-Control-Allow-Origin: *`，不缓存。

WebUI 读取页面 HTML 后，放进 `srcDoc` 沙箱，注入公共样式和脚本，并以入口地址解析相对资源。页面通过 `window.AlonaBot` 调用受控接口读写业务数据，Core 会移除业务响应及其 trailer 中的 `Access-Control-Allow-*`。
