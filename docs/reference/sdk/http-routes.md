# HTTP 路由

本页说明插件、子插件与 Adapter 登记 HTTP 路由的写法、认证与页面标记，面向提供页面或回调端点的组件作者。
更新时机：HTTP 组装器、认证选项或页面标记变化时。

## 登记写法

HTTP 路由以方法和组件内路径开始登记，`Handle` 接收标准库的 `http.Handler`。省略 `Auth` 时要求 Core 管理员会话。

```go
p.HTTP(http.MethodGet, "/settings").PageTitle("Settings").Handle(http.HandlerFunc(showSettings))
p.HTTP(http.MethodGet, "/assets/").Auth(web.AuthStatic).Handle(files)
p.HTTP("GET", "/status").Handle(statusHandler)
```

## 子插件与 Adapter

子插件沿用根插件的 URL 前缀；Adapter 在 `RegisterHTTP(routes web.Registrar)` 内使用同一写法，可用 `PagePurpose(web.PageInstanceConfig)` 标记账号配置页。HTTP 路由在启动时检查 `Handle`，缺少或重复调用时会报告路由的方法与路径。

Core 对插件路由的转发、认证与响应头见[HTTP 入口与路由](../management/http-entry.md)。
