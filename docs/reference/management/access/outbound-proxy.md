# 出站代理

本页说明 Core 与组件访问外网时使用的代理来源、读写端点和生效时机，面向部署 Core 的运维者与嵌入 Core 的开发者。
更新时机：`proxy` 设置的来源、作用范围或生效时机变化时。

`core_config.json` 的 `proxy` 指定出站代理，为空时沿用已有的环境变量。

## 代理的作用范围

| 启动方式 | Core | 已安装组件 | 同进程组件 |
| --- | --- | --- | --- |
| CLI 或 `embedded.New().Run()` | 把 `proxy` 写入进程的 `HTTP_PROXY` 与 `HTTPS_PROXY` | 继承进程环境 | 使用同一进程环境 |
| `embedded.New().Start(ctx)` | 只用于本次 Core 的请求，保留宿主的 `NO_PROXY` | 通过子进程环境取得 `proxy` | 使用宿主进程的代理设置 |

用 `Start(ctx)` 嵌入时，Telegram 的 `proxy_mode=core` 也使用宿主进程的代理，而不是 `proxy`。

Adapter 可以在自己的账号配置中单独指定代理。插件请求渲染服务时的代理规则见[渲染服务](render.md#插件访问)。

## 读写与生效

`GET`/`PUT /api/v1/core/downloads` 可以读写 `proxy`，同一端点的其他字段见[Go 下载与模块代理](../components/source-build.md#go-下载与模块代理)。**修改 `proxy` 后须重启 Core。**
