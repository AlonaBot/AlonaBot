# 查看已保存的秘密

本页说明如何通过管理接口读取已保存的秘密原值，以及读取前的重新认证，面向管理客户端作者与维护这些接口的贡献者。
更新时机：秘密的读取端点、路径写法或 `direct_secret_reveal` 设置变化时。

配置读取接口不返回秘密原值，只用 `{"$secret_set":true}` 表示已经设置。需要原值时，按位置逐个读取。

## 读取端点

| 位置 | 方法与路径 |
| --- | --- |
| 组件配置，包括官方 Agent 的模型提供商 | `POST /api/v1/secrets/{plugin}/{path}/reveal` |
| Adapter 实例配置 | `POST /api/v1/instances/{id}/secrets/{path}/reveal` |
| GitHub 令牌 | `POST /api/v1/core/github/token/reveal` |
| 渲染服务令牌 | `POST /api/v1/core/render/token/reveal` |

成功时返回 `{"value":"…"}`。

- **`path` 的写法**：用点连接各段，数组下标单独占一段，键内的 `~` 与 `.` 分别写成 `~0` 与 `~1`。
- **环境变量引用**：实例配置、GitHub 令牌和渲染令牌返回设置文件中的原文，`${NAME}` 不展开。
- **宿主代码提供的配置**不能读取。
- **审计**：每次成功读取都写入一条 Core 日志，只记录位置，不记录原值。

## 重新认证

缺省情况下，请求体须再次提交管理令牌 `{"token":"…"}`，否则返回 403。

把 `core_config.json` 的 `direct_secret_reveal` 设为 `true` 后可以省略请求体。**此时任何通过管理认证的会话都能读取全部秘密。**

`GET`/`PUT /api/v1/core/secret-reveal` 读写这项设置，格式为 `{"direct":true}`。开启时须附带 `token`，关闭时不需要，修改立即生效。
