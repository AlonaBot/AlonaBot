# 包信息与组件页面

本页说明 Core 与组件更新日志、组件图标与配置图片、包列表字段及组件页面加载的端点和规则，面向 WebUI 与管理客户端作者。
更新时机：更新日志端点、包资源端点或组件页面加载规则变化时。

## Core 更新日志

认证后 `GET /api/v2/core/changelog` 返回 `{"locale":"en-US","entries":[{"version":"0.1.0","markdown":"…"}]}`。

来源为正式 `changelog/v<SemVer>/{en,zh-CN}.md`，排除 unreleased，en 映射 en-US；按 `Accept-Language` 精确或主语言匹配，缺省或未匹配回退英文。条目按 SemVer 倒序，版本无 `v`，未知日期省略 `date`，保留 Markdown。

## 组件更新日志

`GET /api/v2/packages/{id}/changelog` 读取安装包：单文件 CHANGELOG.md 排除 Unreleased，locale 为 en-US；目录形式逐版本按偏好语言精确、规范标签、主语言匹配，最终回退 en-US.md，同级取文件名字典序最小者。未安装或 dev 组件为 404；无正式条目返回 en-US 与空 entries。

## 组件资源与包信息

认证后 `GET /api/v2/packages/{id}/icon` 提供图标，`GET /api/v2/packages/{id}/examples/{path}` 只提供 Active 包引用的配置图片。包列表的 `Name`、`Description`、`Author` 取自包内 `plugin.yaml`，读不到时省略。

## 组件页面加载

组件页面在包的 `pages` 中列出，包含 `path`、`title`，账号配置页面另带 `purpose: "instance_config"`，设置了图标的页面另带 `icon`（SVG 全文）。WebUI 只取图标形状，按主题着色。WebUI 经 `/plugins/{id}` 在沙箱打开页面，账号配置页面在添加或编辑账号的对话框里打开。

WebUI 读取页面 HTML 后统一注入自己选择的公共样式和脚本，再以 `srcDoc` 装载；扩展只引用自身业务资源，通过 `window.AlonaBot` 使用公共 API。相对地址按原页面的有效 `<base>` 解析，页面可通过 `document.baseURI` 读取该地址。

见[页面套件](https://alonabot.github.io/docs/advanced/http#插件页面与页面套件)与[账号配置页面](https://alonabot.github.io/docs/develop/adapter-http#账号配置页面)。
