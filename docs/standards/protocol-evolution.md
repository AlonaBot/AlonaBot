# 协议演进规则

本页规定修改 `.proto` 时怎样保持兼容，面向修改协议的贡献者。
更新时机：协议版本规则或字段号的保留规则变化时。

## 版本与字段号

消息类型与字段号由 [`contracts/proto/alonabot/v1`](../../contracts/proto/alonabot/v1) 定义。

- 已发布的字段号与枚举值保持不变，已有字段的类型保持兼容。
- 删除字段或枚举值时，把名称和编号写入 `reserved`。
- 修改后[重新生成](../development/codegen.md) Go 代码。

[协议编号检查](../../contracts/wirespec_test.go)会拦截对字段号和枚举值的误改。

组件协议版本独立于产品版本，当前版本见[协议版本](../reference/protocol/versioning.md)，协议行为见[协议参考](../reference/protocol/README.md)。
