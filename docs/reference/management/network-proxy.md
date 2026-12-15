# 出站代理

本页说明 Core、宿主进程与已安装组件的出站 HTTP 代理来源，面向在受限网络中部署 Core 的运维者。
更新时机：`proxy` 设置的应用方式或继承规则变化时。

## 代理来源

CLI 和 `embedded.New().Run()` 启动时将 `proxy` 应用于进程的 `HTTP_PROXY` 与 `HTTPS_PROXY`，为空时沿用已有环境。

宿主调用 `embedded.New().Start(ctx)` 时，Core 出站请求使用本次 Core 的 `proxy`，保留宿主的 `NO_PROXY`，未设置 `proxy` 时沿用宿主环境。已安装组件通过子进程环境取得代理。同进程组件使用宿主进程的代理设置，因此嵌入模式下 Telegram 的 `proxy_mode=core` 使用宿主代理。

适配器也可以通过自己的账号配置单独指定代理。

## 读写与生效

`GET`/`PUT /api/v2/core/downloads` 同时读写 `proxy`，见[源码构建](source-build.md#go-下载与模块代理)。修改 `proxy` 后要重启 Core。由插件进程直接发起的图片渲染见[渲染服务设置](render-settings.md)。
