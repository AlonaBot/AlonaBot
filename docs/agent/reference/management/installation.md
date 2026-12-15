# 组件安装

`run` 与库模式（`embedded.New().Start(ctx)` 或 `embedded.New().Run()`）共用 `internal/app` 的同一套 Core 装配；CLI 直接调用它，`embedded` 包提供库模式的薄包装。

组件经管理服务安装与启停，CLI 通过 `base_url` 上的管理 API 操作，从所选 `--data-dir` 自动读取持久凭据并直连本机 listen，Host 沿用 base_url；本机连接地址可用 `--admin-url` 覆盖。

## 安装归档的选择

`install` 的位置参数为已存在的普通文件时使用该归档，其他值按组件 ID 查找可执行文件旁的 `packages/<组件 ID>/`；缺失时列出可用的官方组件 ID。不带位置参数时，当前目录为作者工程便搜索 `bin/`，其他情况搜索当前目录；也检查直接包子目录。

按归档名选择本机平台资产，静态 WebUI 使用 `any/any`，恰好一个候选才安装；零个或多个时列出搜索目录和候选后退出。发现阶段只读，安装经管理 API 完成。

`--archive` 可显式指定归档。位置参数、`--archive` 和 `--source` 互斥；来源确认、归档预检及 `--yes`、`--replace` 沿用管理服务。浏览器上传安装或更新同样只需归档文件。发布顺序见[发行维护](../../releasing.md)。

管理端点与配置读写详见 [管理 API](api.md#管理-api)。

## 组件协议与升级

使用协议 1 的插件、Agent、Adapter 和带入口进程的 WebUI 需要配套版本。运行 `alonabot update <id> --archive <compatible-archive>`，组件处于停用状态时再运行 `alonabot enable <id>`。更新保留配置与数据，并为使用路由快照的组件生成新快照。

安装与更新在确认或停止旧组件前检查清单的 `protocol_min_major`、`protocol_max_major` 和 `required_capabilities`。

协议不匹配返回 `FAILED_PRECONDITION`，例如 `component demo supports protocol major versions 1–1 (Core uses 2); install a component version compatible with this Core`。缺少必需能力时，消息还列出能力名称和版本。

启动、唤醒与回退也先核对目标包。启动或唤醒失败会保留诊断，Core 和其他组件继续运行。

### 路由快照恢复

含 `ServiceSpec.tool` 的未发布协议 2 开发构建所生成的路由快照可能返回 `route snapshot contains unknown fields for route …`。更新到配套版本即可恢复。也可保留数据卸载、重装配套归档后执行 `enable`，新程序从保留代次准备新快照。

### 保留数据重装

保留数据重装后，如果旧代次或新包声明 `prepare_effects: external`，`enable` 会返回 `NEEDS_MANUAL_MIGRATION`。旧版卸载后找不到原代次清单时也需确认。

保持组件停用，备份外部数据，执行 `alonabot reload <id> --manual-migration-approved` 提交新代次，再执行 `alonabot enable <id>`。

### 外部数据迁移

脚本调用 `enable`、`restart`、`pin` 或 `reload` 时，不传 `--yes`。需要执行外部数据迁移时，先停用和备份，再给 `reload`、`update` 或 `rollback` 传入 `--manual-migration-approved`。

### 更新旧 WebUI

WebUI 清单的 `admin_api_min_major` 到 `admin_api_max_major` 必须覆盖 2。安装和启用不兼容的 WebUI 会得到 `FAILED_PRECONDITION`，其中包括组件支持的范围、Core 当前版本及更新说明。Core 升级后，已启用的旧 WebUI 停止提供管理页，访问首页时会看到相同的说明。Core 与其他组件继续运行。

用 Core 的 CLI 执行 `alonabot update <WebUI ID> --archive <兼容归档> --yes`。此前已经启用的 WebUI 会沿用启用意图；此前已停用的 WebUI 再执行 `alonabot enable <WebUI ID>`。客户端请求见[管理会话](api.md#管理会话)。

更新归档和回退目标的清单也须覆盖 Admin API 2。若操作返回 HTTP 412（`FAILED_PRECONDITION`）并提示 WebUI 版本范围，当前兼容代次继续服务。更新时换用兼容归档再执行 `alonabot update`。

回退时用 `GET /api/v2/plugins/{id}/generations` 查保留代次及其版本，确认目标包的清单覆盖 2，再执行 `alonabot rollback <WebUI ID> <兼容代次 ID>` 查看影响，确认后加 `--yes` 重试。没有兼容的保留代次时，使用兼容归档更新。

## 源码构建

安装请求带 `Build: true` 时，Core 不下载 Release 资产，而是从源码构建，例如 `POST /api/v2/packages/install` 的 `{"Source":"AlonaBot/alonabot-adapter-telegram","Build":true,"Ref":"v0.3.0","Confirm":true}`：

1. Core 经 `github_api_base` 将 `Ref`（分支、标签或提交；空串为默认分支）解析为提交，下载 `https://github.com/<owner>/<repo>/archive/<提交>.tar.gz`，解压到 `<data_dir>/staging`。配置了 `github_download_prefix` 就经该前缀下载。

   GitHub 未公开源码 tarball 的摘要；使用前缀时，构建任务日志会警告源码经前缀获取、内容未经摘要校验。请使用可信的下载镜像。
2. 按需下载与 Core 构建版本相同的 Go 发行版到 `<data_dir>/toolchain/go`：从 `go_download_base` 的 JSON 列表（`?mode=json&include=all`，`go.dev/dl/` 与 `golang.google.cn/dl/` 都提供）读取大小与 SHA-256 并核对。
3. 按 `alonabot pack` 的方式为 Core 所在平台打包：`CGO_ENABLED=0`、`GOTOOLCHAIN=auto`，模块经 `goproxy` 下载并按 GOSUMDB（缺省 `sum.golang.org`）校验。

   `GOCACHE`、`GOMODCACHE`、`GOTMPDIR`、`TMPDIR` 与 `HOME` 都在 `<data_dir>/cache` 下，因此 scratch 镜像也能构建。

   Go 子进程只从 Core 继承 `PATH`、`HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY`，Go 设置由构建显式指定（`GOENV=off`、`GOWORK=off`）。
4. 归档照常经过安装预检、来源信任与同类替换确认，来源绑定为 `github.com/<owner>/<repo>`。`Ref` 是 SemVer 标签时版本取标签，并核对 `plugin.yaml` 的版本；其他提交的版本是 `plugin.yaml` 的版本加 `+<12 位提交>`，例如 `0.3.0+4769d92b0a8f`。

更新使用 `POST /api/v2/packages/update` 的 `{"id":"…","confirm":true,"install":{"Build":true,"Ref":"…"}}`，省略 `Source` 时构建已绑定的来源。

### 后台构建任务

构建作为后台任务运行，请求立即返回 202 与 `{"task_id":"…"}`。

`GET /api/v2/tasks/{id}` 返回 `{"id","action":"install|update","status":"running|succeeded|failed","created_at","finished_at","log","result"}`。

`log` 包含各步骤与 go 命令的完整标准错误，`result` 保留操作返回的结果，包括失败时的受影响组件与 warning。

失败时 `http_status` 与 `error` 与同步端点的错误响应一致：需要确认时为 409 与 `{"affected":[…]}`，确认后带 `Confirm: true` 重新提交，构建缓存使重建更快。

### 任务列表与取消

`GET /api/v2/tasks` 列出任务（不含 `log`），`DELETE /api/v2/tasks/{id}` 取消运行中的任务或删除已结束的记录。

同一时间只运行一个构建，其余任务在日志中提示等待；任务只保存在内存中，Core 重启后消失，取消任务或 Core 停机时终止受管 Go 命令及编译后代，确认进程树清空后释放构建锁与暂存目录。

### 构建环境

`GET /api/v2/core/build-environment` 返回 `{"go_version":"go1.27.1","toolchain_bytes":0,"cache_bytes":0}`，未下载工具链时 `go_version` 为空串。

`DELETE /api/v2/core/build-environment?part=toolchain|cache` 删除工具链或缓存，省略 `part` 时两者都删除并返回新的占用；构建运行中返回 412。工具链约占 250 MiB，缓存随构建增长。

### 构建内存

只依赖 AlonaBot SDK 的普通插件构建很轻（实测几百 MiB、十几秒）；依赖较大的组件（例如带 LLM SDK 的 Agent）建议预留约 **2 GiB 可用内存**，扣除 Core 和其他负载的占用。Core 串行编译；Linux 上可用内存偏低时，构建日志会提示，任务继续运行。

小内存机器优先从 Release 安装，或在另一台机器运行 `alonabot pack --target <os>/<arch>`，再上传适配 Core 平台的归档。

### 依赖下载

任务日志提示依赖下载可能受阻时，在系统设置中将 `goproxy` 改为可达的镜像，例如 `https://goproxy.cn,direct`，或设置网络代理 `proxy` 后重启 Core。`goproxy` 修改从下一次构建生效，详见 [Go 下载与代理设置](settings.md#core-设置与-http-入口)。静默提示只追加日志，构建继续运行。

### 构建调优与限制

用 `alonabot tune list` 查看启动调优项：`BUILD_MEMORY_SOFT_LIMIT`（每个 Go 进程 768 MiB）、`BUILD_GOGC`（50）、`BUILD_MEMORY_WARN_BELOW`（1536 MiB，仅 Linux）和 `BUILD_STALL_INTERVAL`（60s）。这些参数仅作用于 Core 的受管工具链。

源码构建不支持 cgo，也不支持私有仓库与私有模块：Core 不向 GitHub 或模块代理发送凭据，也没有 `GOPRIVATE`/`GONOSUMDB` 设置。镜像不含 git，`goproxy` 中的 `direct` 回退在容器内不可用，依赖须能经代理取得。module 须位于仓库根目录，源码不能含符号链接。Windows 主机与以开发版 Go 构建的 Core 尚不支持源码构建。

## 导出诊断包
```fish
alonabot diagnose --data-dir ./data --since 24h -o diagnose.zip
```

默认收集近 24 小时的日志、当前设置和 Active 配置、组件与环境信息，并开启脱敏。`--no-logs`、`--no-settings`、`--no-components` 可分别省略一组，至少保留一组。`-o` 也可写作 `--output`；省略时在当前目录生成 `alonabot-diagnostics-<UTC 时间>.zip`。

在线使用管理 API 和 Bearer token，自动读取 `<data_dir>/admin_token`。默认直连本机 listen 并保留 base_url Host；`--admin-url` 覆盖本机连接地址。连接被拒绝后尝试停机导出；原目录的 core.lock 须未被占用。离线导出只读原目录。

缺少可用的 Adapter 实例 schema 时，默认遮盖该组实例配置的全部叶值，保留结构和完整的 `${环境变量}` 表达式。`--no-redact` 会导出凭证明文；日志可能包含聊天内容，提交 issue 前请先检查归档。
