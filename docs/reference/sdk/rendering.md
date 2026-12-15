# 渲染图片

本页说明 `sdk/render` 的输入、输出选项、调用条件与失败语义，面向把 HTML、Markdown 或模板渲染成图片的插件作者。
更新时机：`render.Request` 字段、默认值、Session 门禁或错误映射变化时。

向媒体示例发送 `/render 你好`，插件会把文字、内置图片和样式渲染成一张卡片。先按 [htmlrender 部署指南](https://github.com/AlonaBot/htmlrender/blob/v0.1.0/docs/deployment.zh-CN.md) 启动独立渲染服务，再配置 [Core 渲染设置](../management/render-settings.md)。

服务设置集中保存在 Core。插件用 `render.Image` 渲染，图片发送用 `media.Image`。

## 从模板发图

```go
p.Command("card").Handle(func(c *sdk.CommandContext, name string) (message.Content, error) {
    img, err := render.Image(c, render.Request{Template: card, Data: name, Assets: assets})
    if err != nil {
        return nil, err
    }
    return media.Image(c, img.ImageBytes)
})
```

完整的 `html/template` 和 `embed.FS` 写法见 [媒体示例](../../../examples/plugins/media/render.go)。模板在插件进程执行。用 `html/template` 保留对用户输入的上下文转义。`text/template` 直接写出文本，省略这层转义。

### 输入与素材

`Request` 从 `HTML`、`Markdown`、`Template` 中选一项，只有模板接受 `Data`。本地 CSS 和图片放进 `Assets`，在文档中写相对路径，以传入的文件系统为根，避免在 HTML 中嵌入 base64 数据。

网络头像用完整网址，由渲染服务加载。新版 Chromium 会阻止页面读取本机和局域网地址，这类图片放进 `Assets`。将中文字体安装在渲染服务所在环境。有独立资源站点时可给出 `BaseURL`，此时省略 `Assets`。

## 输出选项

| 字段 | 默认值与含义 |
| --- | --- |
| `ViewportWidth`、`ViewportHeight` | 800 × 720 CSS 像素 |
| `DeviceScaleFactor` | 1，将 CSS 像素换算为输出像素 |
| `ViewportOnly` | `false`，截取整页。设为 `true` 截取视口 |
| `Selector` | 空。设置后截取第一个匹配元素，与 `Clip` 互斥 |
| `Clip` | `nil`。可设置 `render.Rect`，单位为 CSS 像素 |
| `Format` | `render.PNG`，也可选 `render.JPEG` |
| `JPEGQuality` | 90，可设 1–100 |
| `Transparent` | `false`，使用不透明背景 |
| `ResourceTimeout` | 10 秒，必须为整毫秒，由渲染服务用于加载资源 |

`Request.Engine` 为空时使用服务的默认引擎。v0.1.0 的服务缺省采用 Blitz，部署时可以另设默认值。

## 调用与失败

### Session 门禁

使用配套的 Core v0.6.0 或提供 `core.render.settings` 的开发构建。沿用与 `media.Upload` 相同的 Session 门禁。传入活跃 Handler 的 Context，或在 `OnActivated` 后使用绑定到组件的上下文运行后台任务。

`OnStart`、`OnReady`、`OnSleep`、`OnStop` 中的调用返回 `FailedPrecondition`。同进程运行时，上下文指定所属 Session。

### 失败情况

| 情况 | SDK 返回 |
| --- | --- |
| 未设置渲染地址 | `FailedPrecondition`，提示在 Core 设置中配置 |
| Core 缺少渲染设置服务 | `NotFound`，提示升级 Core |
| 新建渲染客户端时默认 HTTP transport 为空或并非 `*http.Transport` | `FailedPrecondition`，htmlrender v0.1.0 需要克隆标准 transport |
| 连不上渲染服务 | `Unavailable` |
| 请求输入无效或渲染服务返回 HTTP 400 | `InvalidArgument` |
| 渲染服务返回 HTTP 401 | `FailedPrecondition`，提示核对 token |
| 其他 HTTP 错误 | `Internal` |
| 调用取消或期限到达 | `Cancelled` 或 `DeadlineExceeded`，也可用 `errors.Is` 查询原始 context 错误 |

### 错误与连接

用 `errcode.Of(err)` 查错误码，HTTP 状态和完整正文用 `errors.As(err, &httpErr)` 读取，其中 `httpErr` 是 `*render.HTTPError`。模板执行错误原样返回。SDK 沿用传入的 context，Session 关闭时也会取消在途 HTTP 请求。HTTP 连接在设置相同时复用。

`plugintest` 默认使用空地址。
