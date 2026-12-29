# 发行维护

本页说明一次发行包含什么、按什么顺序发布，以及怎样在本机构建和核对候选，面向执行发布的维护者。
更新时机：发行内容、发布工作流、构建参数或镜像内容变化时。

一次 Core 发行提供两种产物：

| 产物 | 内容 | 在哪里获取 |
| --- | --- | --- |
| Core 归档 | 五个平台的 Core 可执行文件 | GitHub Release |
| 容器镜像 | Core 与 [`preinstall.yaml`](../../internal/core/trust/preinstall.yaml) 中的预装组件，支持 Linux amd64 与 arm64 | `ghcr.io/alonabot/alonabot` |

官方组件在各自的仓库发布。安装步骤见[安装](https://alonabot.github.io/docs/usage/install)，组件作者的发布流程见[发布插件](https://alonabot.github.io/docs/advanced/publish)。

## 固定源码与发行说明

1. 选择已经审查的 Core 提交，确认检查通过。
2. 把 `changelog/unreleased/` 中的条目整理到 `changelog/v<版本>/en.md` 与 `zh-CN.md`，标题写实际的发行日期，格式见[更新日志](../../changelog/README.zh-CN.md)。真实平台的结果、失败和已批准的延期都要保留。
3. 运行 `go generate ./internal/core/changelog`，更新 Core 内嵌的更新日志。
4. 预览 Release 正文：

   ```fish
   go run ./scripts/release-notes --version 0.1.0 > /tmp/alonabot-release-notes.md
   ```

## 发布顺序

只发布 Core 时，从第 3 步开始。

1. 组件需要新的 SDK 时，先把组件的 SDK 固定到已审查的 Core 提交，验证并合并组件 PR。
2. 在组件仓库创建 `v<版本>` tag，批准发布，再用 `alonabot plugin install --source AlonaBot/<组件仓库>` 验证能够下载和更新。
3. 合并 Core 源码，创建 `v<版本>` tag。[Release](../../.github/workflows/release.yml) 工作流自动开始。
4. 检查和构建全部通过后，由维护者在 `release-approval` 环境批准一次。
5. 发布完成后更新 README，并把插件模板切换到正式的 SDK tag。

组件必须先于 Core 发布，因为镜像收录的是每个预装组件当时最新的正式 Release。

### 工作流做什么

| 阶段 | 内容 |
| --- | --- |
| 检查 tag | 只接受 `vX.Y.Z`。`v0.6.0-dev.0` 这类开发 tag 不触发发布，手动指定时也会被拒绝 |
| 质量检查 | 与归档构建并行，内容见[手动触发和发布](github-actions.md#手动触发和发布) |
| 归档 | 构建五个平台的 Core 归档和两个 Linux 整合归档，[核对](#核对候选)后测试首次启动，再创建 Release 草稿 |
| 镜像 | 在 amd64 与 arm64 机器上各用整合归档构建一次，检查 CLI、预装程序和 Compose 配置 |
| 批准 | 等待前面全部通过，再等待维护者批准 |
| 发布 | 推送已检查的镜像，更新版本标签与 `latest`，匿名拉取验证后公开 Release |

公开的 Release 只上传五个 Core 归档。整合归档与校验清单保留在工作流产物中。

### 失败处理

发布失败时保留草稿、错误和产物，线上版本不受影响。

- **草稿已经创建，后面的步骤失败**：在原来的 run 中使用 **Re-run failed jobs**，继续使用已有的草稿与归档。
- **tag 已经存在，还没有创建 Release**：手动触发 Release 工作流，用 `tag` 指定它。

已经公开的归档和 tag 保持不变，需要修复时发布新版本。

## 本机构建

```fish
go run ./scripts/dist --version 0.1.0 --out ./dist
```

需要 Go 和网络。

### 构建参数

| 参数 | 说明 |
| --- | --- |
| `--version` | 必填，Core 的版本 |
| `--out` | 必填，输出目录 |
| `--platforms` | 目标平台，缺省为 `linux/amd64,linux/arm64,windows/amd64,darwin/amd64,darwin/arm64` |
| `--bundle` | 构建整合归档，额外收录预装组件 |

使用 `--bundle` 时，构建工具查询每个预装组件最新的正式 Release，下载并核对来源、ID、版本、平台和构建信息。同一次构建的全部平台使用相同的组件版本。

重新构建会再次查询，可能取得更新的组件。需要与已验收的内容完全相同时，直接使用原来的归档。

### 版本注入

发布构建通过 `-ldflags` 写入版本号和 UTC 构建日期，`scripts/dist` 自动完成。手动构建时：

```fish
go build -ldflags '-X main.version=v0.3.0 -X main.buildDate=2026-11-23' -o bin/alonabot ./cmd/alonabot
bin/alonabot --version
```

```text
alonabot version 0.3.0 (2026-11-23)
https://github.com/AlonaBot/AlonaBot/releases/tag/v0.3.0
```

版本号的前导 `v` 可以省略。没有写入日期时不显示括号。

### 归档内容

归档名为 `alonabot-<version>-<os>-<arch>.tar.gz`，Windows 为 `.zip`，包含 Core 可执行文件、`LICENSE` 和记录源码版本的 `source.json`。

整合归档还包含 `packages/<组件ID>/` 下的组件归档，`source.json` 的 `components` 列出收录的组件与版本。

输出目录中还有以下文件：

| 文件 | 用途 |
| --- | --- |
| `SHA256SUMS` | 归档的摘要 |
| `release-notes.md` | 由双语更新日志生成的 Release 正文 |
| `install.sh` | 系统服务的安装与升级脚本 |
| `docker-compose.yml` | 使用 `latest` 镜像的 Compose 配置 |

用户从 main 分支下载安装脚本与 Compose 配置，安装脚本用 GitHub Release 提供的摘要核对归档。因此修改这两个文件会在合并后立即影响用户，不等下一次发布。

## 容器镜像

发布工作流用 [Dockerfile](../../Dockerfile) 的 `published` target，直接装入已核对的整合归档。本机从源码构建时使用默认 target，它会自己运行 `scripts/dist`：

```fish
set version 0.1.0
docker buildx build --platform linux/amd64,linux/arm64 \
  --build-arg VERSION=$version \
  --output type=oci,dest=/tmp/alonabot-$version.oci.tar \
  -t ghcr.io/alonabot/alonabot:$version .
```

只在本机试用时，选择一个平台并改用 `--load`。

镜像的运行环境：

- 以 UID/GID 10001 运行，没有 root 权限，不能再安装系统包。所以 Agent 常用的 Shell、Python、Node、uv、Git 和数据处理命令在镜像中预装，清单见 Dockerfile。
- `HOME` 与数据卷都是 `/data`。用 pip、npm 或 uv 安装的程序放在 `/data/.local`，升级镜像后保留。Python 次版本变化后，pip 包需要重新安装。
- 不包含浏览器，网页截图由[渲染服务](../reference/management/access/render.md)完成。

## 核对候选

按改动影响选择需要核对的平台。之前的结果仍然适用时，直接使用。

| 核对什么 | 工具 |
| --- | --- |
| 归档的文件清单、来源、平台与构建信息，以及安装、更新和数据保留 | [release-check](../../scripts/release-check/README.md) |
| Core CLI 的端到端行为 | [`scripts/integration.py`](official-components.md#core-cli-端到端测试) |
| 各平台的真实运行 | [平台验收](../../scripts/platform/README.md) |
| 崩溃恢复与安装更新 | [场景工具](../../scripts/scenarios/README.md) |

修改 `install.sh` 后先运行 `sh -n deploy/install.sh`。安装、升级、校验失败和卸载需要在获准使用且可以恢复的机器上实际运行。

Windows 的实际运行验收已经批准延期，见 [v0.1.0 更新日志](../../changelog/v0.1.0/zh-CN.md)。
