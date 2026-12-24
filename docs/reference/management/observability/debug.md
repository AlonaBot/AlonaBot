# 调试接口

本页说明 Adapter 调试调用与调试事件注入的管理端点、CLI 和 SDK 调试客户端，面向调试平台接入的 Adapter 作者与管理员。
更新时机：调试端点、CLI 参数或调试客户端字段变化时。

## POST `/api/v1/debug/adapters/call`

会话调用传 `"to":"tg1:group:-100123#45"`，账号调用传 `"instance":"tg1"`。两者同时出现、同时省略或与操作范围不符时返回 `INVALID_ARGUMENT`。

## POST `/api/v1/debug/events`

请求 `{"event":<ProtoJSON>}`；回复用 `replies[].session` 表示会话，同时返回解码所需的 `adapter_id` 和 `account_id`。

## Adapter 调试调用

调试会话用 `alonabot adapter call <操作> --to 'tg1:group:-100123#45'`。账号操作使用 `alonabot adapter call tg1 <操作>`。用 `alonabot adapter actions tg1` 查看操作声明。

SDK 调试客户端的 `debug.Call.To` 为 sid 字符串，`Instance` 仅用于账号。标准操作的 `params` 与返回的 `payload` 保留 ProtoJSON，包括回执的 `Target`。

## 命令菜单操作

`sdk/command.menu` 接收 `instance`，聊天菜单位置写在 `params.menu.scope.chatId`，格式为 `类型:会话ID`，省略话题。
