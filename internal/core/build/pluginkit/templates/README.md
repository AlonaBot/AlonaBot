# alonabot init 模板

`alonabot init` 按组件角色复制本目录下的文件，生成新工程的骨架；`plugin.yaml` 与 `go.mod` 由 CLI 生成，不在这里。

- `common/`：所有角色共用的文件。
- `plugin/`：`plugin` 角色，根入口文件为 `plugin.go`。
- `agent/`：`agent` 角色，根入口文件为 `agent.go`。
- `adapter/`：`adapter` 角色，根入口文件为 `adapter.go`。
- `webui/`：`webui` 角色（带 Go 后台时根入口文件约定为 `webui.go`）。

文件名规则：

- 以 `_` 开头的文件名，生成时把 `_` 换成 `.`，例如 `_gitignore` 生成 `.gitignore`；这样模板本身不会影响本仓库的 Git 行为。
- 以 `.tmpl` 结尾的文件按 `text/template` 渲染，并去掉 `.tmpl` 后缀；`.go` 文件必须带 `.tmpl` 后缀，避免被当成本仓库的源码编译。可用字段为 `.ID` 与 `.AdapterID`。
- 其他文件原样复制。

需要把 HTML、Markdown 或模板发成图片时，导入 `sdk/render`，将结果交给 `media.Image`。在 [`sdk/render`](https://pkg.go.dev/github.com/AlonaBot/AlonaBot/sdk/render) 查看调用条件、`html/template` 的转义与素材写法，Core 设置见[渲染服务设置](../../../../../docs/reference/management/access/settings.md#渲染服务设置)。
