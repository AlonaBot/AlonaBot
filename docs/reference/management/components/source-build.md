# 源码构建

本页说明 Core 从 GitHub 源码构建组件的流程、后台任务、构建环境、Go 下载设置与限制，面向从源码安装组件的管理员与维护者。
更新时机：源码构建步骤、任务端点、构建环境或构建调优参数变化时。

## 构建流程

安装请求带 `Build: true` 时，Core 不下载 Release 资产，而是从源码构建，例如 `POST /api/v1/packages/install` 的 `{"Source":"AlonaBot/alonabot-adapter-telegram","Build":true,"Ref":"v0.3.0","Confirm":true}`：

1. Core 下载 `https://github.com/<owner>/<repo>/archive/<Ref>.tar.gz`（`Ref` 为分支、标签或提交；空串为默认分支，即 `HEAD`），从归档的 pax 全局头读取提交号，解压到 `<data_dir>/staging`。源码下载不访问 GitHub API。请求显式传入 `github_api_base` 时，Core 仍会校验其格式。配置了 `github_download_prefix` 就经该前缀下载。

   SemVer 形式的 `Ref` 先按标签下载 `archive/refs/tags/<Ref>.tar.gz`，返回 404 时再按分支或提交下载。其他名称若同时是分支和标签，GitHub 返回 300，构建失败；此时改用 `refs/heads/<名称>` 或 `refs/tags/<名称>`。

   GitHub 未公开源码 tarball 的摘要；使用前缀时，构建任务日志会警告源码经前缀获取、内容未经摘要校验，读出的提交号也来自这份归档。请使用可信的下载镜像。
2. 选择 Go。`PATH` 中有 Go 1.21 或更新版本时直接使用；它与 Core 的构建版本不同时，由 Go 自动切换到该版本，所需工具链经 `goproxy` 下载。

   没有可用的 Go 时，下载与 Core 构建版本相同的 Go 发行版到 `<data_dir>/toolchain/go`：从 `go_download_base` 的 JSON 列表（`?mode=json&include=all`，`go.dev/dl/` 与 `golang.google.cn/dl/` 都提供）读取大小与 SHA-256 并核对。
3. 按 `alonabot pack` 的方式为 Core 所在平台打包：`CGO_ENABLED=0`、`GOTOOLCHAIN=<Core 的 Go 版本>+auto`，模块经 `goproxy` 下载并按 GOSUMDB（缺省 `sum.golang.org`）校验。

   使用本机的 Go 时，复用它已存在的 `GOCACHE` 与 `GOMODCACHE` 目录。其余情况下这两个目录以及 `GOTMPDIR`、`TMPDIR`、`HOME` 都在 `<data_dir>/cache` 下。构建日志写明所用的 Go 和复用的缓存。

   Go 子进程只从 Core 继承 `PATH`、`HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY`，Go 设置由构建显式指定（`GOENV=off`、`GOWORK=off`）。
4. 归档照常经过安装预检、来源信任与同类替换确认，来源绑定为 `github.com/<owner>/<repo>`。`Ref` 直接填写 SemVer 标签名（如 `v1.2.3`）时版本取标签，并核对 `plugin.yaml` 的版本；其他写法（包括 `refs/tags/v1.2.3`）的版本是 `plugin.yaml` 的版本加 `+<12 位提交>`，例如 `0.3.0+4769d92b0a8f`。

更新使用 `POST /api/v1/packages/update` 的 `{"id":"…","confirm":true,"install":{"Build":true,"Ref":"…"}}`，省略 `Source` 时构建已绑定的来源。

## 后台构建任务

构建作为后台任务运行，请求立即返回 202 与 `{"task_id":"…"}`。

`GET /api/v1/tasks/{id}` 返回 `{"id","action":"install|update","status":"running|succeeded|failed","created_at","finished_at","log","result"}`。

`log` 包含各步骤与 go 命令的完整标准错误，`result` 保留操作返回的结果，包括失败时的受影响组件与 warning。

失败时 `http_status` 与 `error` 与同步端点的错误响应一致：需要确认时为 409 与 `{"affected":[…]}`，确认后带 `Confirm: true` 重新提交，构建缓存使重建更快。

## 任务列表与取消

`GET /api/v1/tasks` 列出任务（不含 `log`），`DELETE /api/v1/tasks/{id}` 取消运行中的任务或删除已结束的记录。

同一时间只运行一个构建，其余任务在日志中提示等待；任务只保存在内存中，Core 重启后消失，取消任务或 Core 停机时终止受管 Go 命令及编译后代，确认进程树清空后释放构建锁与暂存目录。

## 构建环境

`GET /api/v1/core/build-environment` 返回 `{"go_source":"host","go_version":"go1.27.5","toolchain_bytes":0,"cache_bytes":0}`。`go_source` 为 `host`（本机的 Go）或 `downloaded`（Core 下载的 Go），`go_version` 是它的安装版本；两者都没有时，这两个字段为空串。占用只统计 `<data_dir>` 下的目录。

`DELETE /api/v1/core/build-environment?part=toolchain|cache` 删除 `<data_dir>` 下的工具链或缓存，省略 `part` 时两者都删除并返回新的占用，本机的 Go 与缓存不受影响；构建运行中返回 412。工具链约占 250 MiB，缓存随构建增长。

## 构建内存

只依赖 AlonaBot SDK 的普通插件构建很轻（实测几百 MiB、十几秒）；依赖较大的组件（例如带 LLM SDK 的 Agent）建议预留约 **2 GiB 可用内存**，扣除 Core 和其他负载的占用。Core 串行编译；Linux 上可用内存偏低时，构建日志会提示，任务继续运行。

小内存机器优先从 Release 安装，或在另一台机器运行 `alonabot pack --target <os>/<arch>`，再上传适配 Core 平台的归档。

## 依赖下载

任务日志提示依赖下载可能受阻时，在系统设置中将 `goproxy` 设为可达的镜像，例如 `https://goproxy.cn,direct`，或设置[网络代理](../access/settings.md#出站代理) `proxy` 后重启 Core。`goproxy` 修改从下一次构建生效，详见[Go 下载与模块代理](#go-下载与模块代理)。静默提示只追加日志，构建继续运行。

## 构建调优与限制

启动调优项包括 `BUILD_MEMORY_SOFT_LIMIT`（每个 Go 进程的内存软上限）、`BUILD_GOGC`、`BUILD_MEMORY_WARN_BELOW`（仅 Linux）和 `BUILD_STALL_INTERVAL`，缺省值用 `alonabot tune list` 查看，覆盖方式见[调优参数](../access/tuning.md)。这些参数仅作用于 Core 的受管工具链。

源码构建不支持 cgo，也不支持私有仓库与私有模块：Core 在源码构建时不向 GitHub 或模块代理发送凭据，也没有 `GOPRIVATE`/`GONOSUMDB` 设置。镜像不含 git，`goproxy` 中的 `direct` 回退在容器内不可用，依赖须能经代理取得。module 须位于仓库根目录，源码不能含符号链接。Windows 主机与以开发版 Go 构建的 Core 尚不支持源码构建。

## Go 下载与模块代理

`go_download_base`（缺省 `https://go.dev/dl/`，可填 `https://golang.google.cn/dl/`）与 `goproxy`（缺省 `https://proxy.golang.org,direct`）只用于源码构建。

`go_download_base` 须使用以 `/` 结尾的 HTTPS 地址；两项修改均从下一次下载生效，无需重启。`GET`/`PUT /api/v1/core/downloads` 读写这两项以及网络代理 `proxy`，例如 `{"go_download_base":"https://go.dev/dl/","goproxy":"https://proxy.golang.org,direct","proxy":""}`；PUT 只更新给出的字段，非法值返回 400。修改 `proxy` 后要重启 Core。GitHub API 与归档地址见[组件下载镜像](mirrors.md)。
