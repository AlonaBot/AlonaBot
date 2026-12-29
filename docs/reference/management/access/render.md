# 渲染服务

本页说明渲染服务的部署与设置、管理端点、状态检查、试渲染和插件访问方式，面向部署渲染服务的运维者与管理客户端作者。
更新时机：`render` 设置、渲染管理端点、状态值或错误阶段变化时。

渲染服务把 HTML、Markdown 或模板转成图片，独立于 Core 运行。Core 只保存地址与令牌，并交给已就绪的组件；图片、素材和文档内容由插件与渲染服务直接交换。

## 部署与设置

1. 按 [htmlrender 部署指南](https://github.com/AlonaBot/htmlrender/blob/v0.2.0/docs/deployment.zh-CN.md)启动服务。
2. 在 `core_config.json` 填入 Core 和组件进程都能访问的地址：

```json
{
  "render": {
    "enabled": true,
    "endpoint": "http://127.0.0.1:8999",
    "token": "${RENDER_TOKEN}"
  }
}
```

| 设置 | 缺省值 | 规则 |
| --- | --- | --- |
| `enabled` | `false` | 只改开关时，地址和令牌保持不变 |
| `endpoint` | 空 | 带主机的 HTTP(S) 基址，不含用户名、密码、查询和片段；开启后仍为空表示尚未配置 |
| `token` | 空 | 可用 `${NAME}` 引用环境变量；服务无需鉴权时留空 |

- **无效地址**：手工写入文件的无效地址在运行时按空处理，管理接口则返回 400。
- **早期设置文件**没有 `enabled` 时，地址非空即视为开启。
- **生效时机**：通过管理接口保存后，下一次渲染立即使用新值。手动编辑文件的生效时机见[Core 设置](settings.md#生效时机与命令行覆盖)。

## 管理端点

以下端点都须通过管理认证。

| 方法与路径 | 用途 |
| --- | --- |
| `GET /api/v1/core/render` | 读取设置 |
| `PUT /api/v1/core/render` | 修改设置，成功返回 `{}` |
| `GET /api/v1/core/render/status` | [检查服务状态](#服务状态) |
| `POST /api/v1/core/render/test` | [试渲染](#试渲染)，请求体为 `{}` 或空 |

### 读取与修改设置

`GET` 只报告令牌是否已设置：

```json
{"enabled":true,"endpoint":"http://renderer:8999","token":{"$secret_set":true}}
```

`PUT` 提交需要修改的字段：

```json
{"enabled":true,"endpoint":"http://renderer:8999","token":"${RENDER_TOKEN}"}
```

| 提交内容 | 结果 |
| --- | --- |
| 省略字段，或 `enabled`、`endpoint` 为 `null` | 保留原值 |
| `token` 为 `null` 或空串 | 清除令牌 |
| 地址无效，或把 `{"$secret_set":true}` 当作令牌提交 | 返回 400 |

关闭服务只需提交 `{"enabled":false}`。文件中还没有 `enabled` 时，首次 `PUT` 会把当前有效的开关一并写入；请求中给出布尔值时以请求为准。

### 服务状态

```json
{
  "status": "ready",
  "enabled": true,
  "endpoint": "http://renderer:8999",
  "configured": true,
  "service": {
    "version": "0.2.0",
    "capabilities": ["restricted"],
    "engines": {"chromium": {"state": "ready", "concurrency": 1}}
  }
}
```

| `status` | 含义 |
| --- | --- |
| `disabled` | 已关闭，不访问服务 |
| `unconfigured` | 已开启但地址为空，不访问服务 |
| `ready` | 服务可用，并支持受限渲染（`restricted`） |
| `restricted_unsupported` | 服务可访问，但不支持受限渲染 |
| `unavailable` | 查询失败，附 `error_stage` 和脱敏的 `error` |

- **`configured`** 只表示地址非空。
- **`service`** 在查询成功时附带。引擎可带 `error`，旧版服务的 `capabilities` 可能为 `null`。
- **状态检查不验证令牌**：它只访问公开的 `/healthz`。要确认令牌有效，使用[试渲染](#试渲染)。

### 试渲染

试渲染使用已保存的设置，先检查开关、地址和服务能力，再提交一份固定的受限 Chromium 文档。成功响应：

```json
{
  "ok": true,
  "image": {"media_type": "image/png", "data_base64": "…", "width": 408, "height": 178},
  "duration_ms": 52,
  "engine": "chromium"
}
```

`data_base64` 是原始 PNG，`duration_ms` 是渲染服务报告的耗时。Core 不保存试渲染结果。

渲染失败时仍返回 HTTP 200，`ok` 为 `false`，省略耗时：

```json
{"ok":false,"error_stage":"auth","error":"render service returned HTTP 401: invalid bearer token"}
```

### 错误阶段

服务状态与试渲染共用 `error_stage`：

| 阶段 | 含义 |
| --- | --- |
| `config` | 设置有误，或服务未开启、未配置 |
| `connect` | 无法连接 |
| `health` | 健康检查返回 HTTP 错误 |
| `capability` | 不支持受限渲染 |
| `request` | 构造请求失败 |
| `auth` | 令牌无效 |
| `input` | 服务拒绝了输入 |
| `render` | 渲染失败 |
| `response` | 响应无法读取或解析；图片损坏，或与 `X-Render-Width`、`X-Render-Height`（像素）不符 |

错误文本优先取服务返回的 JSON `error` 字段，返回前遮盖令牌原文及其 JSON 转义形式。

## 插件访问

插件直接向渲染服务发出 HTTP 请求。

- **跨容器部署**：地址填写插件所在容器能访问的服务名。
- **代理**：请求遵循进程的 `HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY`。渲染服务在局域网内需要直连时，把它的地址加入 `NO_PROXY`。

组件读取设置的协议见[渲染设置](../../protocol/builtin-services.md#渲染设置)。
