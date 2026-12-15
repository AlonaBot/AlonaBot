# 独立 Bot 与 Adapter HTTP

本页说明 Adapter 登记托管 HTTP 路由的方式，以及 `adapter.NewBot` 独立运行时的 HTTP 入口与监听设置，面向实现平台回调或独立运行 Bot 的 Adapter 作者。
更新时机：`adapter.HTTPRegistrar`、`adapter.NewBot` 的 HTTP 入口或监听规则变化时。

## 托管 HTTP 路由

Adapter 实现 `adapter.HTTPRegistrar` 后，每次 Session 启动时可在 `RegisterHTTP(routes web.Registrar)` 中用 `routes.HTTP(method, path).Handle(handler)` 登记包级 HTTP 路由。写法与插件路由相同，见[HTTP 路由](http-routes.md)；Core 的转发、认证与代理凭证见[HTTP 入口与路由](../management/http-entry.md#adapter-路由与代理凭证)。

## 独立 Bot 的 HTTP 入口

`adapter.NewBot` 的 `Bot.Handler(token)` 提供 `POST /send`、`GET /operations` 和 `POST /call`。操作列表和调用使用 `contracts/debugapi` 的结构，目录来自已冻结的 Adapter 平台动作。

平台回调保留相对路径，OneBot 11 使用 `/ws/<instance>`，QQ 使用 `/webhook/<instance>`。经 Core 代理时路径另含 `/plugins/<component-id>` 前缀。

## 挂载与监听

使用 `Start(ctx)` 时由宿主挂载 `bot.Handler(token)`。使用 `Run()` 时，若账号由 `Instance` 提供，配置全部来自代码，只有调用了 `Listen(addr, token)` 才开启 HTTP。

QQ webhook 和 OneBot 11 反向 WebSocket 在这种用法下需要 `Listen` 才能接收平台消息。若账号来自工作目录的 `bot.json`，文件可提供监听地址和令牌，`Listen` 可同时覆盖两项。使用文件设置且省略地址时默认监听 `127.0.0.1:8090`。

独立 Bot 的资源与账号配置校验见[组件资源](component-resources.md#独立-bot)。
