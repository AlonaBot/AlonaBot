# 包信息与组件页面

本页说明 Core 与组件更新日志、组件图标与配置图片、包列表字段及组件页面加载的端点和规则，面向 WebUI 与管理客户端作者。
更新时机：更新日志端点、包资源端点或组件页面加载规则变化时。

## Core 更新日志

认证后 `GET /api/v3/core/changelog` 返回 `{"locale":"en-US","entries":[{"version":"0.1.0","markdown":"…"}]}`。

来源为正式 `changelog/v<SemVer>/{en,zh-CN}.md`，排除 unreleased，en 映射 en-US；按 `Accept-Language` 精确或主语言匹配，缺省或未匹配回退英文。条目按 SemVer 倒序，版本无 `v`，未知日期省略 `date`，保留 Markdown。

## 组件更新日志

`GET /api/v3/packages/{id}/changelog` 读取安装包：单文件 CHANGELOG.md 排除 Unreleased，locale 为 en-US；目录形式逐版本按偏好语言精确、规范标签、主语言匹配，最终回退 en-US.md，同级取文件名字典序最小者。未安装或 dev 组件为 404；无正式条目返回 en-US 与空 entries。

## 组件资源与包信息

认证后 `GET /api/v3/packages/{id}/icon` 提供图标，`GET /api/v3/packages/{id}/examples/{path}` 只提供 Active 包引用的配置图片。包列表的 `Name`、`Description`、`Author` 取自包内 `plugin.yaml`，读不到时省略。

## 组件页面加载

插件、Adapter 和 Agent 在 `plugin.yaml` 中声明静态页面。例如：

```yaml
pages:
  dir: frontend/dist
  items:
    - {id: mcp, title: MCP, icon: icons/mcp.svg, entry: mcp.html}
    - {id: home, title: Home}
```

`pages` 可省略。声明时须提供相对工程根的 `dir` 和非空的 `items`。页面 `id` 在组件内唯一，匹配 `^[a-z][a-z0-9_-]*$`，`title` 须含非空白字符。`entry` 默认 `index.html`，`icon` 可省略。两者均相对 `dir`，须指向常规文件。路径用 `/` 分隔，禁止绝对路径、`.`、`..`、反斜杠和符号链接。打包会收录整个目录，只在其中放置可供页面读取的静态文件。

`GET /api/v3/packages` 在各组件的 `pages` 中按声明顺序返回 `component_id`、`id`、`title`、可选的 `icon` 地址和 `entry` 地址。用组件 ID 和页面 ID 保存选择。标题按 `Accept-Language` 逐键匹配，例如 `i18n/zh-CN.json` 中的 `{"pages":{"home":"首页"}}`，缺失时使用清单标题。

直接访问 `/plugin-pages/{component_id}/{revision}/{file...}` 需要管理认证。使用列表给出的完整地址，升级或开发资源重新发布后重新获取。Core 在组件休眠时直接提供文件，停用或卸载后撤下页面并拒绝访问。目录和缺失文件均返回 404。

WebUI 认证读取 HTML，在 `srcDoc` 沙箱中注入公共样式和脚本，以入口地址解析相对资源。Cookie 会话取得的地址允许沙箱在该会话有效期内无 Cookie 加载同组件同代次的子资源。页面静态响应带沙箱 CSP、`nosniff`、对应 MIME 和 `Access-Control-Allow-Origin: *`。业务数据通过 `window.AlonaBot` 调用受控接口，Core 清除业务响应及 trailer 中的 `Access-Control-Allow-*`。
