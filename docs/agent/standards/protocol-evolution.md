# 协议演进规则

本页规定修改组件协议与 `.proto` 源文件时的版本与兼容纪律，面向修改协议的贡献者。
更新时机：协议版本规则或字段号保留纪律变化时。

## 版本与字段号

组件协议版本与产品版本独立。当前消息类型与字段号由 [contracts/proto/alonabot/v1](../../../contracts/proto/alonabot/v1) 定义。修改 `.proto` 源文件后重新生成 Go 产物。保留已发布的字段号与枚举值；删除的名称和编号须 reserved，已有字段类型保持兼容。[协议编号检查](../../../contracts/wirespec_test.go) 保护这些标识。

当前版本、帧、Session 与各服务的协议行为见[协议参考](../../reference/protocol/README.md)。
