# 源码构建

本页说明 Core 从 GitHub 源码构建组件的流程、后台任务、构建环境、Go 下载设置与限制，面向管理客户端作者与维护构建流程的贡献者。
更新时机：源码构建步骤、任务端点、构建环境或构建调优参数变化时。

安装或更新请求带 `Build: true` 时，Core 下载源码并在本机构建，不下载 Release 归档。安装示例，发送到 `POST /api/v1/packages/install`：

```json
{"Source": "AlonaBot/alonabot-adapter-telegram", "Build": true, "Ref": "v0.3.0", "Confirm": true}
```

更新示例，发送到 `POST /api/v1/packages/update`。省略 `Source` 时构建组件已绑定的来源：

```json
{"id": "telegram", "confirm": true, "install": {"Build": true, "Ref": "v0.3.0"}}
```

`Ref` 是分支、标签或提交，省略时使用仓库的默认分支。

## 构建流程

1. **下载源码**。从 `https://github.com/<owner>/<repo>/archive/<Ref>.tar.gz` 下载，解压到 `<data_dir>/staging`，并从归档中读取提交号。
2. **选择 Go**，见[使用哪个 Go](#使用哪个-go)。
3. **打包**。与 `alonabot pack` 相同，只构建 Core 所在平台。模块经 `goproxy` 下载，并按 Go 的校验数据库核对。
4. **安装**。构建出的归档照常经过预检、来源信任与替换确认，来源绑定为 `github.com/<owner>/<repo>`。

### 源码下载

- 不访问 GitHub API。请求中带 `github_api_base` 时，仍会检查它的格式。
- `Ref` 是版本号时先按标签下载，标签不存在再按分支或提交下载。
- 其他名称同时是分支和标签时，GitHub 返回 300，构建失败。改用 `refs/heads/<名称>` 或 `refs/tags/<名称>`。
- 配置了 `github_download_prefix` 时，经该前缀下载。GitHub 没有公布源码归档的摘要，因此**内容不经摘要校验**，提交号也来自这份归档。构建日志会给出警告，请使用可信的下载镜像。

### 使用哪个 Go

| `PATH` 中的 Go | Core 的处理 |
| --- | --- |
| Go 1.21 或更新 | 直接使用。版本与 Core 的构建版本不同时，Go 自动切换到该版本，所需工具链经 `goproxy` 下载 |
| 没有，或版本更早 | 下载与 Core 构建版本相同的 Go 到 `<data_dir>/toolchain/go` |

下载 Go 时，Core 从 `go_download_base` 的文件列表（`?mode=json&include=all`）读取大小与 SHA-256 并核对，自定义的下载地址也要提供这份列表。

使用本机的 Go 时，复用它已有的构建缓存与模块缓存。其他缓存与临时文件都在 `<data_dir>/cache` 下。构建日志会写明使用的 Go 和复用的缓存。

Go 子进程只继承 Core 的 `PATH`、`HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY`，不读取本机的其他 Go 设置。

### 组件版本

| `Ref` | 组件版本 |
| --- | --- |
| 直接写版本标签，如 `v1.2.3` | 取自标签，并核对 `plugin.yaml` 中的版本 |
| 其他写法，包括 `refs/tags/v1.2.3` | `plugin.yaml` 的版本加提交号的前 12 位，如 `0.3.0+4769d92b0a8f` |

## 后台构建任务

构建请求立即返回 202 与 `{"task_id":"…"}`，构建在后台运行。

| 端点 | 作用 |
| --- | --- |
| `GET /api/v1/tasks` | 列出任务，不含 `log` |
| `GET /api/v1/tasks/{id}` | 读取一个任务 |
| `DELETE /api/v1/tasks/{id}` | 取消运行中的任务，或删除已结束的记录 |

| 任务字段 | 说明 |
| --- | --- |
| `id`、`action` | 任务 ID；操作为 `install` 或 `update` |
| `status` | `running`、`succeeded` 或 `failed` |
| `created_at`、`finished_at` | 创建与结束时间 |
| `log` | 各步骤的记录与 Go 命令的完整标准错误 |
| `result` | 操作的结果，失败时也保留受影响的组件与警告 |
| `http_status`、`error` | 失败时返回，内容与直接安装的错误响应一致 |

- **需要确认**：`http_status` 为 409，`error` 为 `{"affected":[…]}`。带 `Confirm: true` 重新提交，缓存会让再次构建更快。
- **排队**：同一时间只运行一个构建，其他任务在日志中提示正在等待。
- **取消与停机**：终止 Go 命令及其全部子进程，确认进程结束后才允许下一个构建，并清理暂存目录。
- **不持久化**：任务只保存在内存中，Core 重启后消失。

## 构建环境

`GET /api/v1/core/build-environment` 返回：

```json
{"go_source": "host", "go_version": "go1.27.5", "toolchain_bytes": 0, "cache_bytes": 0}
```

- `go_source` 为 `host`（本机的 Go）或 `downloaded`（Core 下载的 Go），`go_version` 是它的版本。两者都没有时，这两个字段为空串。
- 占用只统计 `<data_dir>` 下的目录。工具链约占 250 MiB，`cache_bytes` 包括 `cache` 与 `staging`，口径见[存储管理](../api.md#存储管理)。

`DELETE /api/v1/core/build-environment?part=toolchain|cache` 删除 `<data_dir>` 下的工具链或缓存，返回新的占用。省略 `part` 时两者都删除。本机的 Go 与缓存不受影响。清理缓存时会一并删除暂存目录，与生命周期操作或组件管理工作冲突时返回 409。构建锁已被占用时返回 412。

## 构建内存

- 只依赖 AlonaBot SDK 的普通插件占用很少，实测几百 MiB、十几秒。
- 依赖较大的组件，例如带 LLM SDK 的 Agent，建议在 Core 和其他负载之外预留约 **2 GiB 可用内存**。

Core 串行编译。Linux 上可用内存偏低时，构建日志会提示，任务继续运行。

小内存机器优先从 Release 安装，或在另一台机器上运行 `alonabot pack --target <os>/<arch>`，再上传归档。

## Go 下载与模块代理

| 设置 | 缺省值 | 用途 |
| --- | --- | --- |
| `go_download_base` | `https://go.dev/dl/` | 下载 Go，可改为 `https://golang.google.cn/dl/`。必须是以 `/` 结尾的 HTTPS 地址 |
| `goproxy` | `https://proxy.golang.org,direct` | 下载 Go 模块与工具链 |

这两项只用于源码构建，修改后从下一次下载生效，不需要重启。

`GET`/`PUT /api/v1/core/downloads` 读写这两项和[网络代理](../access/outbound-proxy.md) `proxy`：

```json
{"go_download_base": "https://go.dev/dl/", "goproxy": "https://proxy.golang.org,direct", "proxy": ""}
```

`PUT` 只更新给出的字段，值无效时返回 400。修改 `proxy` 后要重启 Core。GitHub API 与归档的地址见[组件下载镜像](mirrors.md)。

构建日志提示依赖下载可能受阻时，构建仍在继续。可以把 `goproxy` 改为能访问的镜像，例如 `https://goproxy.cn,direct`，或设置 `proxy` 后重启 Core。

## 构建调优与限制

| 调优参数 | 作用 |
| --- | --- |
| `BUILD_MEMORY_SOFT_LIMIT` | 每个 Go 进程的内存软上限 |
| `BUILD_GOGC` | Go 进程的垃圾回收频率 |
| `BUILD_MEMORY_WARN_BELOW` | 可用内存低于此值时提示，仅 Linux |
| `BUILD_STALL_INTERVAL` | Go 命令无输出多久后提示下载可能受阻 |

缺省值用 `alonabot tune list` 查看，覆盖方式见[调优参数](../access/tuning.md)。它们只影响 Core 运行的 Go 命令。

源码构建有以下限制：

- 不支持 cgo。
- 不支持私有仓库与私有模块。Core 不向 GitHub 或模块代理发送凭据，也没有 `GOPRIVATE`、`GONOSUMDB` 设置。
- `goproxy` 中的 `direct` 需要主机装有 git，官方镜像已预装。
- 源码的 Go module 必须在仓库根目录，源码中不能有符号链接。
- Windows 主机和用开发版 Go 构建的 Core 不能使用源码构建。
