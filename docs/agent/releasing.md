# 发行维护

Core 发行与整合镜像保留在主仓。公开五平台归档只包含 Core；Docker Compose 镜像包含 Core 与 [`internal/core/trust/preinstall.yaml`](../../internal/core/trust/preinstall.yaml) 列出的预装组件（当前为 Agent、WebUI、Builtin）。预装组件及 Telegram、OneBot 11、QQ Adapter 在各自仓库发布；纯 Core 部署可按需安装。

安装步骤见[用户文档](https://alonabot.github.io/docs/usage/install)，组件作者的发布流程见[插件指南](https://alonabot.github.io/docs/advanced/publish)。

## 固定源码与发行说明

1. 选择已审查的 Core 提交和发行版本，确认相应检查通过。
2. 将用户可见变更整理到 `changelog/v<版本>/en.md` 与 `zh-CN.md`，按[更新日志格式](../../changelog/README.zh-CN.md)写入单版本标题和实际发行日期，执行 `go generate ./internal/core/manage` 更新 Core 管理 API 内嵌的双语原文。保留真实平台结果、资源实测失败和已批准的延期。日常条目放在 `changelog/unreleased/`。
3. 如需随 Core 发布组件改动，先将组件 SDK 对准已验证的 Core 提交并发布组件，再创建 Core tag。插件模板随后更新至正式 SDK tag。

生成的 Release 正文按 `English`、`简体中文` 分区，分类使用三级标题。生成器去掉源文件的版本标题与 HTML 编辑注释，版本由 Release 顶部的 `v<版本>` 展示：

```fish
go run ./scripts/release-notes --version 0.1.0 > /tmp/alonabot-release-notes.md
```

## 构建 Core 与内部整合归档

在主仓根目录执行：

```fish
go run ./scripts/dist --version 0.1.0 --out ./dist
```

### 构建参数

构建需要 Go 和网络。默认只构建当前 checkout 的 Core。

镜像使用的内部整合归档显式添加 `--bundle`，构建时按 [`internal/core/trust/preinstall.yaml`](../../internal/core/trust/preinstall.yaml) 逐个查询预装组件仓库的最新正式 GitHub Release，再按返回的具体 tag 下载，核对包内来源、ID、版本、平台、build-info 与资源，组件归档逐字收录到整合归档；前端在 WebUI 自身发布时构建。

默认目标为 `linux/amd64,linux/arm64,windows/amd64,darwin/amd64,darwin/arm64`，用 `--platforms linux/amd64,linux/arm64` 选择子集。

### 归档内容

每个平台生成 `alonabot-<version>-<os>-<arch>.tar.gz`，Windows 为 `.zip`；默认归档仅含 Core 可执行文件、MIT 许可证与记录源码版本的 `source.json`。

`--bundle` 额外收录 `packages/<组件ID>/`，每个组件目录含本平台组件归档，`source.json` 的 `components` 以组件 ID 为键列出实际整合的组件与版本。WebUI 包包含后台进程和同一份前端产物。

整合模式的 `<输出目录>/packages/<组件ID>/` 汇集所选平台归档。同次整合构建的所有目标平台使用同一组组件 tag；重新构建时会再次查询正式 Release。需要复用已经验收的内容时，使用原构建归档。Core 版本由 `--version` 注入，并通过 `GET /api/v2/core` 读取。

纯 Core 归档可以先构建；内部整合归档与 Compose 镜像需要预装清单中各组件的最新正式 Release 提供目标平台归档。商店正式验收使用匿名可读的公开索引和已发布的 WebUI；商店接口与收录流程见[商店操作](../reference/management/component-store.md)。

### 公开资产与安装

公开 Release 仅上传五个平台归档；源码 zip 与 tar.gz 由 GitHub 自动提供。安装脚本从主仓 `main/deploy/install.sh` 下载，Compose 从 `main` 根目录下载，默认使用 `latest`；需要固定版本时，将镜像标签改为具体版本号。安装器通过 GitHub Release API 的资产摘要校验官方归档。

### 辅助文件

构建和验收输出目录还包含以下辅助文件，保留在 Actions artifact 中：

- `SHA256SUMS`：该输出目录中归档的完整性摘要。
- `install.sh`：系统服务安装与升级入口。
- `docker-compose.yml`：默认使用 `latest` 的整合镜像安装入口，可手动固定版本。
- `release-notes.md`：从当前版本双语 changelog 生成的正式正文。

## 构建容器镜像

发布工作流先对选定 tag 并行运行完整 race、Core CLI 端到端测试、五平台构建与发行工具检查，通过后将五平台 Core 归档写入 `dist/core`，将 Linux amd64/arm64 内部整合归档写入 `dist/bundle`。两种归档均核对静态资产，首次启动验收使用纯 Core 归档。公开 Release 只上传 `dist/core` 中的五份归档。

两个原生架构 runner 从 `dist/bundle` 的对应归档构建 `published` target。源码构建仍可通过根 Dockerfile 的默认 target 调用 dist：

```fish
set version 0.1.0
docker buildx build --platform linux/amd64,linux/arm64 \
  --build-arg VERSION=$version \
  --output type=oci,dest=/tmp/alonabot-$version.oci.tar \
  -t ghcr.io/alonabot/alonabot:$version .
```

### 本机验收

本机验收可用 `--load` 构建单平台镜像。发行工作流通过 `docker run --rm <候选镜像> --help` 核对 Core CLI，并用 `docker compose -f docker-compose.yml config --quiet` 解析 Compose 配置。Core 的登录与凭证重启持久化由纯 Core 归档首启测试覆盖；组件业务验收在各组件仓库执行。

镜像采用 scratch、UID/GID 10001、独立 `/data` 卷与 init，端口只发布到 loopback。使用需要 shell、Node 或 Python 的 MCP stdio 工具时，自行构建含相应运行时的镜像。

## 核对候选

### 静态资产与生命周期

[release-check](../../scripts/release-check/README.md)默认核对 Core 归档的完整清单、来源、目标平台与 build-info；添加 `--bundle` 后同时核对预装清单中各组件的归档清单、包内容和 build-info，并在新目录保存逐项结果。生命周期检查只运行纯 Core 候选，并复用本仓 configdb 示例验证安装、更新与数据保留；`--bundle` 仅执行静态资产检查。

按改动影响选择目标，复用仍适用的历史证据。

### 端到端测试

Core CLI 端到端测试运行 `uv run --no-project python scripts/integration.py`。平台、崩溃恢复与安装更新分别使用[平台工具](../../scripts/platform/README.md)和[场景工具](../../scripts/scenarios/README.md)。交叉构建结果与实际运行结果分别记录。Windows 实跑已批准延期，原结果见[v0.1.0 发布说明](../../changelog/v0.1.0/zh-CN.md)。

### 安装脚本

修改 `install.sh` 后执行 `sh -n deploy/install.sh`。真实 systemd/launchd 安装、升级、校验失败和卸载在授权、可恢复的环境验收。

## 发布组件与整合发行

### 组件版本

每个组件仓库的同版本 Release 只上传各平台 tar.gz，源码压缩包由 GitHub 自动提供。来源、组件 ID、版本、平台和归档名必须与包内声明一致；用 `alonabot install --source AlonaBot/<组件仓库>` 验证公开下载与后续更新。

Core Release 工作流只接受 `vX.Y.Z` 格式的正式标签。推送 `v0.6.0-dev.0` 等开发源码锚点时跳过发行，手动运行时门禁会在质量检查前拦截这类标签。

### 发布顺序

需要随 Core 交付组件变更时，先发布这些组件；仅发布 Core 时直接从第 3 步开始：

1. 将待发布组件的 SDK 固定到已审查的 Core 提交；验证并合并组件 PR。
2. 在待发布组件的仓库创建 `v<版本>` tag，触发各自 Release 工作流。工作流从固定源码构建五平台包并只上传归档，正文读取 `changelog/<版本>/en-US.md` 与 `zh-CN.md`，去掉各自的版本标题后按语言分区。
3. 验证并合并 Core 源码后创建 Core `v<版本>` tag。Release 工作流构建五平台 Core 归档，并按预装清单选取各组件的最新正式 Release，构建双 Linux 平台内部整合归档，核对归档、组件身份及许可证，并验收纯 Core 归档首次启动，再创建只包含 Core 归档的 Release 草稿。

   正文读取 `dist/core/release-notes.md`。
4. 原生 amd64、arm64 runner 各自解压本次内部整合归档，通过 Dockerfile 的 `published` target 构建镜像，运行 Core CLI `--help` 并解析发行 Compose 配置；通过后推送平台镜像并合并版本 tag 与 `latest`。
5. 首次发布时，先在组织 Settings → Packages → Package creation 中允许 Public，再将 GHCR 包的 visibility 设置为 public。工作流匿名拉取两架构，运行宿主架构的 Core CLI 并解析公开 Compose 配置后公开 Release；随后更新 README、回写本机维护记录，并将插件模板切到正式 SDK tag。

### 失败处理

发布失败时保留草稿、完整错误、产物与当前线上版本，修复受影响步骤后继续。archives 已成功创建草稿、后续 image 或 publish 失败时，在原 run 使用 **Re-run failed jobs**，复用已有草稿与归档。

`workflow_dispatch` 的 `tag` 指向已存在 tag，适用于该 tag 尚未创建 Release 的情况；常规发行保留已公开资产与 tag。

### v0.1.0 归档重包

2026-11-21 经维护者批准，v0.1.0 原地将五个整合归档替换为纯 Core 归档：复用原 Core 二进制，保留原 tag 和整合镜像，重新生成归档摘要与发行正文。

旧归档摘要随之失效，用户需重新下载并按 Release API 摘要校验。该次重包手动消费原已验证产物；旧 tag 的工作流源码保留原状，新流程随之后的源码 tag 使用。

## 简化组件资产的切换顺序

1. 先发布并验证采用归档安装流程的 Core，保留历史组件旁车，使旧部署有升级入口。新 Core 可直接读取历史平台归档；纯 Core 发行可先于组件发行完成。
2. 发布采用单归档上传和商店读取流程的 WebUI，再发布 Agent、Adapter、插件与模板的工作流变更。组件和模板使用新 Core CLI 打包前，先将 CLI/SDK 固定到已发布的精确版本。通过 CLI 与 WebUI 验证在线安装、更新、来源拒绝以及数据保留。
3. 新 Core 和 WebUI 均验证通过后，逐个列出五个组件仓库的历史 Release 资产，仅删除 `release.json`、`release.json.sig`、`release.pub`。保留平台归档、源码、Release 正文和 tag。此步骤须在具备发布授权的会话中执行。
4. 清理完成后逐仓核对资产只含平台归档，并重新验证公开在线安装。旧 Core 在线安装及更新需先升级；已安装组件和用户数据继续保留。整合发行仍按上文从正式发行获取组件。

## Schema 文件名切换的发行准备

插件与 Agent 使用 `plugin_config_schema.json`；Adapter 保留 `adapter_config_schema.json`。先发行使用新 Schema 文件名的 SDK/Core，再让 Agent 和 WebUI 固定该真实版本并重新构建。Agent 的 Schema 与 WebUI 的 Schema fixtures 须同步。

新 SDK 发布前，`test`、`build`、`check` 可通过临时 `go.work` 将组件接到本地 Core。

`pack` 会使用临时 `-modfile`；本地打包时复制组件源码到临时目录，在副本的 `go.mod` 添加指向本地 Core 的 `replace`，再执行 `env GOWORK=off alonabot pack <临时副本目录>`。组件源码保留已有真实 module 版本。

组件发布后，下一次整合构建会读取最新正式发行的归档。

用户先停用旧组件、升级 Core，再经管理端更新新包并启用；配置值和数据保留。
