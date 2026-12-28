# 组件安装

本页说明组件的安装来源与归档选择、安装与启停端点、代次以及组件协议检查与升级，面向安装和维护组件的管理员与管理客户端作者。
更新时机：安装来源、安装端点、代次行为或协议检查变化时。

`run` 与库模式（`embedded.New().Start(ctx)` 或 `embedded.New().Run()`）共用 `internal/core/app` 的同一套 Core 装配；CLI 直接调用它，`embedded` 包提供库模式的薄包装。

组件经管理服务安装与启停，CLI 通过 `base_url` 上的管理 API 操作，从所选 `--data-dir` 自动读取持久凭据并直连本机 listen，Host 沿用 base_url；本机连接地址可用 `--admin-url` 覆盖。

## 安装归档的选择

`install` 的位置参数为已存在的普通文件时使用该归档，其他值按组件 ID 查找可执行文件旁的 `packages/<组件 ID>/`；缺失时列出可用的官方组件 ID。不带位置参数时，当前目录为作者工程便搜索 `bin/`，其他情况搜索当前目录；也检查直接包子目录。

按归档名选择本机平台资产，静态 WebUI 使用 `any/any`，恰好一个候选才安装；零个或多个时列出搜索目录和候选后退出。发现阶段只读，安装经管理 API 完成。

`--archive` 可显式指定归档。位置参数、`--archive` 和 `--source` 互斥；来源确认、归档预检及 `--yes`、`--replace` 沿用管理服务。浏览器上传安装或更新同样只需归档文件。发布顺序见[发行维护](../../../agent/releasing.md)。

## 运行平台与适配器推荐

想让插件只在 Windows、Linux x64 和 Apple 芯片的 Mac 上运行，同时推荐两种 QQ 适配器，可以在工程 `plugin.yaml` 加入以下字段。

```yaml
platforms: [windows, linux/x64, macos/aarch64]
adapters:
  - qq:
      source: github.com/example/qq
      version: "^1.2.0"
  - qq:
      source: github.com/community/qq
      version: ">=2.0.0"
  - telegram
```

`platforms` 省略时沿用原有目标。系统名覆盖该系统的全部[发行目标](../../../../contracts/manifest/manifest.go)，`系统/架构` 只匹配指定组合。`macos` 对应 `darwin`，`x64` 和 `x86_64` 对应 `amd64`，`aarch64` 对应 `arm64`。批量打包前检查全部目标，Core 在安装、启动、更新和回退时核对宿主环境。静态 WebUI 归档沿用 `any/any`。

`adapters` 按 `adapter_id` 精确匹配本地实现。只写平台名时，WebUI 从已配置的商店查找该平台。指定实现时同时填写清单中的 `source` 和 SemVer 范围 `version`，同一平台的每个来源只写一次。版本提示只针对同一来源。插件启用和消息订阅独立于推荐列表。旧 `adapter_dependencies` 会被忽略，`plugin_dependencies` 继续生效。

## 安装预览

管理员向 `POST /api/v1/packages/install/preview` 发送与安装相同的请求。返回的 `Target` 包含 `ID`、`Role`、`Source`、`Version`、`AdapterID`、`Platforms`、`Adapters` 和源码 `Commit`。`Affected` 列出信任和替换影响，`Incompatible` 列出超出推荐范围的组件 ID。预览一个待选适配器时可在 JSON 中传入 `RecommendedVersion` 比较实际版本。`Build` 预览返回 202，经[后台任务](source-build.md)读取结果，只解析源码清单。

确认后向安装端点重发请求，将原样的 `Target` 放入 JSON 的 `Expected` 或 multipart 的 `expected` 文本段。目标变化时重新预览。安装仍按需确认信任与替换，原有客户端可直接安装。

## 安装端点

`POST /api/v1/packages/install`，使用导出 `InstallRequest` 字段 `Archive`、`Source`、`ID`、`Confirm`、`Replace`、`Build`、`Ref`、`Expected`，见[安装请求与预览目标](../../../../internal/core/packages/install.go)。`Build` 返回 202 与任务 ID，见[源码构建](source-build.md)。

### JSON 安装请求

本地 JSON 安装提供 Core 主机上的 `Archive` 路径，身份和来源取自归档内 `plugin.yaml`；在线安装只提供 `Source: "owner/repo"`，Core 从最新 Release API 选择平台归档。可选 `ID` 约束期望身份。

程序包的[协议检查](#组件协议与升级)失败时，安装、更新和回退在确认前返回 412 / FAILED_PRECONDITION。首次来源信任和同类替换按需确认；后续更新与保留记录重装继续核对来源和身份。

`Package.PublisherKeyID`、`Package.Signed` 保留历史记录含义；新安装及成功更新或重装后分别为空和 false。

### 浏览器上传归档

浏览器对 install/update 端点发送 `multipart/form-data`：必填一个文件 part `archive`；可选文本 `confirm=true|false`；仅 install 可带 `replace=true|false` 和 `expected`，仅 update 必填文本 `id`。

文件 part 带 `filename`，文本 part 省略；未知或重复 part、缺文件或更新 ID、错误布尔值和截断请求返回 400 / INVALID_ARGUMENT。

认证先于上传解析；归档流式写入独占临时目录，沿用安装大小与预检限制，调用完成后清理。确认响应为 409 与完整 `affected`，确认后重新上传归档并带 `confirm=true`。预检在修改旧组件前完成，来源绑定不符返回 403 / PERMISSION_DENIED；更新沿用身份、pin 与依赖检查并保留用户数据。

## 启停与版本端点

### 启用、停用、重启、重载

`POST /api/v1/packages/{action}`，`{"id":"demo"}`；disable 可能要求 `confirm`

### 更新

`POST /api/v1/packages/update`，`{"id":"demo","confirm":false,"install":{"Source":"owner/repo"}}`

### 回退

`POST /api/v1/packages/rollback`，`{"id":"demo","generation":"retained-generation","confirm":false}`

### 固定版本

`POST /api/v1/packages/pin`，`{"id":"demo","constraint":"1.2.3"}`，空串解除。

### 卸载

`POST /api/v1/packages/uninstall`，`{"id":"demo","purge":0,"confirm":false}`，清理前展示实际对象。

### 代次

reload 和更新建立独立受管 SQLite 候选代次，数据从来源代次复制；来源代次没有数据库时从空库开始。restart 保持 Active；提交后的 OnReady 失败保留新 Active 并进入 Degraded。`GET /api/v1/plugins/{id}/generations` 列出保留代次。开发组件的 update/rollback/uninstall 为 412。

## 组件协议与升级

旧组件协议（包括 2.0）的插件、Agent、Adapter 和带入口进程的 WebUI 必须更新为协议 3.0。运行 `alonabot plugin update <id> --archive <compatible-archive>`，组件处于停用状态时再运行 `alonabot plugin enable <id>`。更新保留配置与数据，并为使用路由快照的组件生成新快照。升级前准备整套新旧组件归档和状态目录备份；平台动作默认权限的变化与回退步骤见[组件协议 3.0 升级](../../../agent/development/upgrade-component-protocol-3.md)。

安装与更新在确认或停止旧组件前检查清单的 `protocol_min_major`、`protocol_max_major` 和 `required_capabilities`。

协议不匹配返回 `FAILED_PRECONDITION`，例如 `component demo supports protocol major versions 2–2 (Core uses 3); install a component version compatible with this Core`。缺少必需能力时，消息还列出能力名称和版本。

启动、唤醒与回退也先核对目标包。启动或唤醒失败会保留诊断，Core 和其他组件继续运行。

### 历史 Release 资产

Core 从 Release 的平台归档安装与更新，不读取 `release.json`、`release.json.sig`、`release.pub` 旁车资产，历史 Release 的平台归档同样可直接安装。不采用归档安装流程的旧 Core 需先升级 Core，才能在线安装和更新组件；已安装组件和用户数据继续保留。

### 配置 Schema 文件名

插件与 Agent 的配置 Schema 为 `plugin_config_schema.json`，Adapter 为 `adapter_config_schema.json`。更新使用该文件名的组件包时，先停用旧组件、升级 Core，再经管理端更新新包并启用；配置值和数据保留。

### 路由快照恢复

含 `ServiceSpec.tool` 的未发布协议 2 开发构建所生成的路由快照可能返回 `route snapshot contains unknown fields for route …`。更新到配套版本即可恢复。也可保留数据卸载、重装配套归档后执行 `enable`，新程序从保留代次准备新快照。

### 保留数据重装

保留数据重装后，如果旧代次或新包声明 `prepare_effects: external`，`enable` 会返回 HTTP 412（`NEEDS_MANUAL_MIGRATION`）。旧版卸载后找不到原代次清单时也返回此错误。

保持组件停用，备份外部数据，执行 `alonabot plugin reload <id> --manual-migration-approved` 提交新代次，再执行 `alonabot plugin enable <id>`。

### 外部数据迁移

`reload`、`update` 或 `rollback` 需要手动迁移时，管理 API 返回 HTTP 412，响应体的 `code` 为 `NEEDS_MANUAL_MIGRATION`。直接替换安装包时也会检查外部副作用。脚本应读取 `code` 区分手动迁移和普通前置条件错误（`FAILED_PRECONDITION`）。

脚本调用 `enable`、`restart`、`pin` 或 `reload` 时，不传 `--yes`。需要执行外部数据迁移时，先停用和备份，再给 `reload`、`update` 或 `rollback` 传入 `--manual-migration-approved`。

### 更新不兼容的 WebUI

WebUI 清单的 `admin_api_min_major` 到 `admin_api_max_major` 必须覆盖 3；带后台进程的包同时需要组件协议 3.0。安装和启用不兼容的 WebUI 会得到 `FAILED_PRECONDITION`，其中包括组件支持的范围、Core 当前版本及更新说明。Core 升级后，已启用的不兼容 WebUI 停止提供管理页，访问首页时会看到相同的说明。Core 与其他组件继续运行。

官方 WebUI 安装来源与随附包匹配且随附版本更高时，执行 `alonabot plugin update alonabot-webui-admin --yes`。指定本地归档时，用新版 Core 的 CLI 执行 `alonabot plugin update <WebUI ID> --archive <兼容归档> --yes`。此前已经启用的 WebUI 会沿用启用意图；此前已停用的 WebUI 再执行 `alonabot plugin enable <WebUI ID>`。客户端请求见[管理 API](../api.md)。

更新归档和回退目标的清单也须覆盖 Admin API 3。若操作返回 HTTP 412（`FAILED_PRECONDITION`）并提示 WebUI 版本范围，当前兼容代次继续服务。更新时换用兼容归档再执行 `alonabot plugin update`。

回退时用 `GET /api/v1/plugins/{id}/generations` 查保留代次及其版本，确认目标包的清单覆盖 3，再执行 `alonabot plugin rollback <WebUI ID> <兼容代次 ID>` 查看影响，确认后加 `--yes` 重试。没有兼容的保留代次时，使用兼容归档更新。
