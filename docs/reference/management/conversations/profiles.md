# 配置文件与会话访问

本页说明配置文件（Profile）的管理端点、会话与实例指派、聊天目录、会话访问名单及字段批量替换，面向管理员与管理客户端作者。
更新时机：Profile 端点、指派规则、会话访问判断或字段替换规则变化时。

本页的路径省略 `/api/v1` 前缀。

## 配置文件

- `GET`/`POST /profiles`
- `PATCH`/`DELETE /profiles/{id}`
- 指定、插件、平台、工具覆盖见[配置文件路由](../../../../internal/core/manage/profile_api.go)

## 会话指派

### GET `/profiles/assignments`

`sessions` 每项为 `{"session":"tg1:group:-100123","profile":"work"}`，`instances` 映射保留。

### PUT `/profiles/assignments/sessions`

`{"session":"tg1:group:-100123","profile":"work"}`；设 `profile:null` 解除。实例缺省仍向 `/profiles/assignments/instances/{instance}` 提交 `{"profile":"work"}`。

### CLI 会话指派

CLI 会话指派用 `alonabot profile assign work tg1:group:-100123`，解除用 `alonabot profile unassign tg1:group:-100123`。末参不含冒号时操作实例缺省，例如 `alonabot profile assign work tg1`。

## 聊天目录

### GET `/chats`

分页返回 `{chats,total}`，以 `session` 为身份，`instance_id` 与 `chat_type` 可用于展示；返回 `adapter_id`（例如 `telegram`），实例从配置移除后仍能得知会话所属平台。每页上限见[调优参数](../access/tuning.md#分页上限)。

### DELETE `/chats`

`?session=<sid>`；URL 编码完整 sid，Core 在同一事务内解绑并删除目录记录，即使对应实例已从配置移除。

## 会话访问

### 访问判断

在配置文件的「平台与消息」中设置会话访问。Core 按会话单独指定、实例缺省、`default` 的顺序选择配置文件，再应用该配置文件的模式：`all`（缺省）允许所有会话；`allow` 只允许列表中的会话，空列表拒绝全部；`deny` 只拒绝列表中的会话，空列表允许全部。被拒绝的会话不会触发命令或进入 Agent、插件事件处理，Core 也会拒绝发送。

全局会话拒绝也约束入站事件和发送，对同一平台上的所有机器人与话题生效。全局会话拒绝使用平台作用域，例如 `telegram:group:-100123`。

### 读取与替换名单

用 `GET`/`PUT /profiles/{id}/session-access` 读取或整体替换模式和列表，例如 `{"mode":"allow","sessions":["main:group:-100123#42"]}` 或 `{"mode":"deny","sessions":["tg1:group:-100123#45"]}`。话题与聊天分别匹配。替换前 Core 会校验所有 sid 中的实例已配置，实例可处于停止状态。

每次最多提交 1000 项，重复项只保留第一次。升级展开的长名单完整返回并继续生效，提交超限名单时报出实际项数，原名单保留。省略 `sessions` 或传空数组会清空列表，`all` 模式下列表仍保存，但不参与判断。

## Agent 开关

配置文件中的 Agent 使用插件开关 `enabled`，缺省启用。关闭后，该配置文件下所有会话停止使用 Agent，其他插件代这些会话发起的 Agent 请求也会被拒绝。管理员仍可按原命令权限执行 `/agent on`。仅切换开关时，触发方式和其他覆盖字段保持原值。

以下固定服务仅供当前安装的 Agent 在有效调用中使用。

- `core.profile.set_agent` 接收 `google.protobuf.BoolValue`，要求父调用为对应的管理员启停命令，返回当前配置文件的 `ProfileSummary`。
- `core.profile.check_agent` 接收含完整 SID 的 `google.protobuf.StringValue`，返回 `google.protobuf.BoolValue`，表示目标会话当前绑定的配置文件是否启用该 Agent。

## 字段批量替换

`core.profile.replace_field` 要求 `ProfileReplaceFieldRequest.admin_grant` 携带当前私有管理页请求的凭证。请求依赖管理身份通过时，代理签发 `X-Alonabot-Admin-Grant`；插件在 handler 内通过 `web.AdminGrant(r)` 读取并传入，请求返回即注销。

凭证绑定插件与 Session 代次，仅靠 `Anyone` 或 `Check` 通过的请求和转发给 WebUI 后台的请求均无凭证。

### 发布与异步重载

`updated_base` 表示基础配置已通过 Replace 发布，组件将在本次管理页请求结束、凭证注销后异步重载。同一请求内多次替换只触发一次 Reload；重载后对齐原 Pending 草稿的代次与修订，重载或对齐失败的完整错误写入 Core 日志。
