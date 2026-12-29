# 组件安装

本页说明组件的安装来源、安装与启停端点、代次以及组件协议检查与升级，面向安装和维护组件的管理员与管理客户端作者。
更新时机：安装来源、安装端点、代次行为或协议检查变化时。

组件的安装与启停都由 Core 的管理服务执行。CLI 通过管理 API 操作：从 `--data-dir` 读取持久凭据，直连本机的监听地址，并沿用 `base_url` 的 Host。连接地址可用 `--admin-url` 覆盖。

命令行启动的 Core 与库模式（`embedded` 包）使用同一套装配，因此安装规则相同。

## 安装来源

| 来源 | 命令行 | 管理 API |
| --- | --- | --- |
| Core 主机上的归档 | `alonabot plugin install <归档>` 或 `--archive <归档>` | `Archive` |
| 发行包随附的组件 | `alonabot plugin install <组件 ID>` | 用 `Archive` 指定随附归档 |
| GitHub 最新 Release | `--source owner/repo` | `Source` |
| GitHub 源码 | 无 | `Source` 与 `Build: true`，见[源码构建](source-build.md) |
| 浏览器上传的归档 | 无 | `multipart/form-data`，见[上传归档](#浏览器上传归档) |

命令行的位置参数、`--archive` 与 `--source` 互斥。

### 安装归档的选择

`alonabot plugin install` 按以下顺序确定归档：

1. 位置参数是已存在的普通文件时，使用这个文件。
2. 位置参数是其他值时，把它当作组件 ID，在可执行文件旁的 `packages/<组件 ID>/` 中查找。找不到时列出随附的组件 ID。
3. 没有位置参数时，搜索当前目录及其直接子目录。当前目录是组件工程时改为搜索 `bin/`。

按归档名匹配本机平台，静态 WebUI 的归档适用于所有平台。没有位置参数时，恰好有一个候选才会安装，否则列出搜索目录和候选后退出。

发布顺序见[发行维护](../../../development/releasing.md)。

## 运行平台与适配器推荐

组件工程的 `plugin.yaml` 可以限制运行平台，并推荐配套的 Adapter：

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

### `platforms`

- 只写系统名时，包含该系统的全部[发行目标](../../../../contracts/manifest/manifest.go)；`系统/架构` 只匹配这一个组合。
- 可以使用别名：`macos` 即 `darwin`，`x64` 和 `x86_64` 即 `amd64`，`aarch64` 即 `arm64`。
- 省略时不限制平台。静态 WebUI 的归档仍为 `any/any`。
- 批量打包前检查全部目标。安装、启动、更新和回退时，Core 核对本机平台，不匹配时返回 501 / `UNSUPPORTED`。

### `adapters`

- 只写平台名时，WebUI 从已配置的商店中查找该平台的 Adapter。
- 指定某个实现时，必须同时写 `source` 和 SemVer 范围 `version`。同一平台的每个来源只能写一次。
- 版本范围只用于比较同一来源的 Adapter。
- 推荐列表不影响插件启用和消息订阅。

旧字段 `adapter_dependencies` 会被忽略，`plugin_dependencies` 继续生效。

## 安装端点

`POST /api/v1/packages/install` 接受 JSON 或上传的归档。

### JSON 安装请求

| 字段 | 说明 |
| --- | --- |
| `Archive` | Core 主机上的归档路径，与 `Source` 二选一 |
| `Source` | GitHub 的 `owner/repo`，安装最新 Release 中本机平台的归档 |
| `ID` | 可选，期望的组件 ID |
| `Confirm` | 确认来源信任与替换影响 |
| `Replace` | 允许替换同类组件 |
| `Expected` | 预览返回的 `Target`，见[安装预览](#安装预览) |
| `Build`、`Ref` | 从源码构建，返回 202 与任务 ID，见[源码构建](source-build.md) |
| `github_api_base`、`github_download_prefix` | 本次使用的 GitHub 地址，见[组件下载镜像](mirrors.md) |

组件的身份和来源取自归档内的 `plugin.yaml`。字段定义见[安装请求与预览目标](../../../../internal/core/packages/install.go)。

### 信任与替换确认

以下情况需要确认。未带 `Confirm` 时返回 409 与 `{"affected":[…]}`，此时尚未改动已安装的组件。

- **首次信任来源**：官方组件的来源，以及安装记录中出现过的来源，不需要再次确认。
- **替换同类组件**：Agent、WebUI 和同一平台的 Adapter 各只能安装一个。没有 `Replace` 时返回 409 / `ALREADY_EXISTS`。替换会先卸载旧组件并保留它的数据；旧组件已启用时，新组件也会启用。
- **替换 Adapter**：旧组件的实例配置会保留，但不会迁移给新组件。

命令行会先列出这些影响，用 `--yes` 确认，用 `--replace` 允许替换。

开发组件不能被替换。重新安装已卸载的组件时，来源和身份必须与保留的记录一致，否则返回 403 / `PERMISSION_DENIED`。仍保留着后台进程代次的 WebUI 不能换成静态 WebUI，除非用 `alonabot plugin uninstall --purge-data` 清除它的数据。

`Package.PublisherKeyID` 与 `Package.Signed` 只保留历史记录，新安装、更新或重装后分别为空和 `false`。

### 浏览器上传归档

浏览器向安装或更新端点发送 `multipart/form-data`：

| 段 | 适用端点 | 说明 |
| --- | --- | --- |
| `archive` | 安装、预览、更新 | 必填，文件段，必须带 `filename` |
| `confirm` | 安装、预览、更新 | 可选，`true` 或 `false` |
| `replace` | 安装、预览 | 可选，`true` 或 `false` |
| `expected` | 安装、预览 | 可选，预览返回的 `Target` |
| `id` | 更新 | 必填，组件 ID |

- 文本段不能带 `filename`。未知或重复的段、缺少必填段、布尔值错误或请求被截断时，返回 400 / `INVALID_ARGUMENT`。
- 先认证，再解析上传内容。归档流式写入独占的临时目录，沿用安装的大小与预检限制，请求结束后清理。
- 需要确认时返回 409 与完整的 `affected`。确认后重新上传归档，并带上 `confirm=true`。
- 上传更新不能批准[外部数据迁移](#外部数据迁移)。

## 安装预览

`POST /api/v1/packages/install/preview` 接受与安装相同的请求，只检查，不安装。

| 返回字段 | 说明 |
| --- | --- |
| `Target` | 组件的 `ID`、`Role`、`Source`、`Version`、`AdapterID`、`Platforms`、`Adapters` 和源码的 `Commit` |
| `Affected` | 需要确认的信任与替换影响 |
| `Incompatible` | 版本不在推荐范围内的组件 ID |

- **安装预览过的目标**：把 `Target` 原样放入 JSON 的 `Expected`，或上传请求的 `expected`。目标已变化时返回 412，需要重新预览。
- **比较 Adapter 版本**：预览候选 Adapter 时，可以在 JSON 中用 `RecommendedVersion` 传入推荐范围。
- **预览源码构建**：带 `Build` 时返回 202，从[后台任务](source-build.md#后台构建任务)读取结果。它只解析源码中的清单，不编译。

预览不是必需步骤，客户端可以直接安装。

## 启停与版本端点

以下端点都使用 `POST /api/v1/packages/{action}`，请求体中的 `id` 为组件 ID。

| `action` | 其他字段 | 作用 |
| --- | --- | --- |
| `enable` | 无 | 检查必需依赖后启动，并记录为已启用 |
| `disable` | `confirm` | 停止并记录为已停用 |
| `restart` | 无 | 用当前代次重新启动进程 |
| `reload` | `manual_migration_approved` | 用待生效配置建立新代次 |
| `update` | `confirm`、`install`、`manual_migration_approved` | 更新到新的安装包 |
| `rollback` | `generation`、`confirm`、`manual_migration_approved` | 切回一个保留的代次 |
| `pin` | `constraint` | 固定允许更新到的精确版本，空串解除 |
| `uninstall` | `purge`、`confirm` | 卸载 |

有其他组件依赖它时，`disable`、`update`、`rollback` 和 `uninstall` 需要确认。清理数据的卸载总是需要确认。未带 `confirm` 时返回 409 与 `affected`。

### 更新

```json
{"id": "demo", "confirm": false, "install": {"Source": "owner/repo"}}
```

`install` 使用[安装请求](#json-安装请求)的字段。省略来源时，优先使用随附的新版本，否则使用组件已绑定的 GitHub 仓库。

新安装包的 ID、角色和平台必须与已安装的组件相同，来源不同时返回 403 / `PERMISSION_DENIED`。更新会检查 `pin` 与依赖，保留用户数据。带后台进程的 WebUI 不能更新为静态 WebUI。

### 回退

```json
{"id": "demo", "generation": "retained-generation", "confirm": false}
```

回退会丢弃该代次之后的本地写入，因此**总是需要确认**。只能回退到当前代次以外的保留代次。

### 卸载

`purge` 决定清理范围，确认时会列出实际的清理对象：

| `purge` | 命令行 | 删除内容 |
| --- | --- | --- |
| `0` | 缺省 | 只删除安装包，保留数据、配置与来源绑定 |
| `1` | `--purge-data` | 另外删除代次、数据库与运行数据 |
| `2` | `--purge` | 另外删除配置、安装绑定与它的 Adapter 实例 |

### 代次

[代次](../../../concepts/state-generations.md)的行为因操作而异：

- **`reload` 与 `update`** 建立新的代次，数据库从来源代次复制。来源代次没有数据库时，从空库开始。
- **`restart`** 沿用当前代次。
- 新代次提交后 `OnReady` 失败时，保留新代次，组件进入 `Degraded`。

`GET /api/v1/plugins/{id}/generations` 列出保留的代次，每项包含 `id`、`version`、`created_at`、`active` 和 `has_db`。

开发组件不能更新、回退或卸载，返回 412。

## 组件协议与升级

协议主版本低于 3 的插件、Agent、Adapter 和带后台进程的 WebUI 必须更新到协议 3.0：

1. 备份整套新旧组件归档与状态目录。
2. 运行 `alonabot plugin update <id> --archive <compatible-archive>`。
3. 组件处于停用状态时，再运行 `alonabot plugin enable <id>`。

更新保留配置与数据，并为使用路由快照的组件生成新快照。平台动作默认权限的变化与回退步骤见[组件协议 3.0 升级](../../../upgrading/upgrade-component-protocol-3.md)。

### 协议检查

Core 检查清单的 `protocol_min_major`、`protocol_max_major` 和 `required_capabilities`。不匹配时返回 412 / `FAILED_PRECONDITION`，例如：

```text
component demo supports protocol major versions 2–2 (Core uses 3); install a component version compatible with this Core
```

缺少必需能力时，消息还会列出能力名称和版本。

- **安装与更新**：在要求确认、停止旧组件之前检查。
- **启动、唤醒与回退**：先检查目标安装包。启动或唤醒失败会保留诊断，Core 和其他组件继续运行。

### 历史 Release 资产

Core 只读取 Release 中的平台归档，不读取 `release.json`、`release.json.sig` 和 `release.pub`，因此历史 Release 的平台归档也能直接安装。

依赖这些文件的旧 Core 需要先升级，才能在线安装和更新组件。已安装的组件和用户数据会保留。

### 配置 Schema 文件名

插件与 Agent 的配置 Schema 为 `plugin_config_schema.json`，Adapter 为 `adapter_config_schema.json`。

更新到使用这些文件名的组件包时，依次停用旧组件、升级 Core、经管理端更新组件包，再启用。配置值和数据会保留。

### 路由快照恢复

含 `ServiceSpec.tool` 的协议 2 开发构建从未正式发布，它生成的路由快照可能报错 `route snapshot contains unknown fields for route …`。可以用两种方式恢复：

- 更新到配套版本。
- 保留数据卸载，重装配套归档后执行 `enable`。新程序会从保留的代次准备新快照。

### 保留数据重装

以下情况，保留数据重装后执行 `enable` 会返回 412 / `NEEDS_MANUAL_MIGRATION`：

- 旧代次或新安装包声明了 `prepare_effects: external`。
- 旧版卸载后找不到原代次的清单。

处理步骤：

1. 保持组件停用，备份外部数据。
2. 执行 `alonabot plugin reload <id> --manual-migration-approved` 提交新代次。
3. 执行 `alonabot plugin enable <id>`。

### 外部数据迁移

`reload`、`update` 或 `rollback` 涉及外部数据时返回 412，响应体的 `code` 为 `NEEDS_MANUAL_MIGRATION`。组件从未启动过、更新时直接替换安装包的情况也会检查。

先停用组件并备份外部数据，再带 `manual_migration_approved: true` 或 `--manual-migration-approved` 重试。其他操作带上这个字段时返回 400。

脚本应读取 `code`，区分手动迁移和普通的前置条件错误 `FAILED_PRECONDITION`。`enable`、`restart`、`pin` 和 `reload` 没有 `--yes` 参数。

### 更新不兼容的 WebUI

WebUI 清单的 `admin_api_min_major` 到 `admin_api_max_major` 必须包含 3。带后台进程的包还需要组件协议 3.0。

安装或启用不兼容的 WebUI 返回 412 / `FAILED_PRECONDITION`，消息包含组件支持的范围、Core 当前的版本和更新说明。升级 Core 后，已启用但不兼容的 WebUI 停止提供管理页，访问首页会看到同样的说明。Core 与其他组件继续运行。

**更新 WebUI**

- 官方 WebUI，且随附版本更高：`alonabot plugin update alonabot-webui-admin --yes`
- 使用本地归档：用新版 Core 的 CLI 执行 `alonabot plugin update <WebUI ID> --archive <兼容归档> --yes`

原来已启用的 WebUI 更新后仍然启用；原来已停用的，再执行 `alonabot plugin enable <WebUI ID>`。客户端请求见[管理 API](../api.md)。

**更新或回退被拒绝时**

更新归档和回退目标的清单也必须包含 Admin API 3，否则返回 412，当前代次继续服务。更新时换用兼容的归档；回退时按以下步骤选择代次：

1. 用 `GET /api/v1/plugins/{id}/generations` 查看保留的代次及其版本，确认目标包的清单包含 3。
2. 执行 `alonabot plugin rollback <WebUI ID> <兼容代次 ID>` 查看影响。
3. 确认后加 `--yes` 重试。

没有兼容的保留代次时，用兼容归档更新。
