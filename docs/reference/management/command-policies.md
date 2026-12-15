# 命令策略

本页说明命令策略的查询与覆盖端点及其约束范围，面向管理员与管理客户端作者。
更新时机：命令策略端点、返回字段或约束范围变化时。

## 端点

`GET`/`PUT` `/api/v2/plugins/{id}/policies`。GET 返回在线或已提交休眠路由、策略与名称覆盖。

## 约束范围

命令策略（含插件作用域）只约束命令路由。事件仍按全局禁止、会话访问、配置文件插件开关与路由声明的权限判断。

## 返回字段

命令策略查询始终为每条命令返回布尔字段 `dynamic_availability`，表示是否登记了 `AvailableWhen`。

命令查询的 `match` 为 `path`、`regex`、`keyword`、`startswith`、`endswith`、`fullmatch` 或 `raw`。正则路由附带 `regex`，文本匹配路由附带 `patterns`，启用忽略大小写时返回 `ignore_case: true`。
