# 嵌入 Core

本页说明在 Go 程序中用 `embedded` 建造者运行 Core、挂载 HTTP 服务、配置实例与插件以及处理启动日志，面向在宿主程序中嵌入 Core 的贡献者。
更新时机：`embedded` 建造者的方法、HTTP 挂载或停机行为变化时。

主程序用 `embedded.New().Plugin(hello.New()).Console().Run()` 装配终端对话。省略 `Console()` 时继续提供管理端口，终端输入由应用自己掌管。现有的 `DataDir`、`Listen`、日志与调优设置都可链式调用。

## 挂载 HTTP 服务

已有 HTTP 服务用 `Start(ctx)` 启动 Core，然后挂载公开路由：

```go
core, err := embedded.New().
    BaseURL("https://example.com/bot").
    Plugin(hello.New()).
    Start(ctx)
if err != nil {
    return err
}
mux.Handle("/bot/", http.StripPrefix("/bot", core.Handler()))
```

`BaseURL` 的路径与挂载前缀一致。宿主入口公开已登记的插件路由、平台回调和媒体链接，私有业务路由返回 401。用 `Listen` 单独开启管理 API、WebUI 和需登录的页面。取消启动 context 后调用 `core.Wait()`。Core 拒绝新请求，关闭升级连接并等待普通请求排空，满 `STOP_TOTAL`（见[调优参数](../../reference/management/access/tuning.md)）后断开仍未完成的请求。

未设置 `DataDir` 时使用临时目录，清理后才返回。

## 实例与插件

用 `Instance` 和 `PluginConfig` 配置同一建造者登记的组件。代码会完整替换同名账号及指定组件的配置对象。管理端可查看脱敏后的有效配置。要修改这些配置，更新宿主代码后重新启动。用 `Admin` 追加运行期管理员。已安装组件继续从数据目录或管理端配置。

## 启动日志

嵌入启动中 Core 日志的去向、组件日志的归属以及文件日志与调用追踪的关闭见[调用追踪](../architecture/observability.md#嵌入启动)。出站代理见[出站代理](../../reference/management/access/settings.md#出站代理)。
