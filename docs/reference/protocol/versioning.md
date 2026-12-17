# 协议版本与能力协商

本页说明组件协议的当前版本、主版本检查、包清单声明与握手时的版本和能力协商，面向构建、打包组件或排查握手失败的维护者与组件作者。
更新时机：协议版本、协商规则或包清单的协议声明变化时。

修改 `.proto` 时遵循的字段号与兼容纪律见[协议演进规则](../../agent/standards/protocol-evolution.md)。

## 当前版本

组件协议版本为 **3.0**，与产品版本独立。Core、插件、Adapter、Agent 和带后台进程的 WebUI 须配套构建，不兼容协议 2.0；静态 WebUI 不握手，仍校验 Admin API 主版本；Protobuf 包路径 `alonabot/v1` 和既有载荷 `schemaVersion=1` 保留。扩展资源按定义 Schema 的 `x-alonabot-resource` 注解处理，见[原生扩展资源](../message/model.md#原生扩展资源)。

## 主版本检查

认证后的不同主版本握手返回 `FAILED_PRECONDITION: protocol major version mismatch`，拒绝帧采用对端主版本以供对端 SDK 解码；已建立 Session 的主版本校验保持严格。

## 打包声明

打包从目标构建所用 SDK 的 `sdkOffer` 提取主版本和必需能力。Core 在进程启动和读取路由快照前校验包清单的声明，Session 握手继续核对双方实际支持的版本与能力。安装与升级时的检查和拒绝行为见[组件协议与升级](../management/components/installation.md#组件协议与升级)。

## 版本与能力协商

协议 major 必须相同，协商 minor 取双方支持的较小值；required capabilities 必须双方支持，`http_listener` 版本为 1。注册与生命周期载荷见 [control.proto](../../../contracts/proto/alonabot/v1/control.proto) 和 [route.proto](../../../contracts/proto/alonabot/v1/route.proto)。服务相关能力见[服务调用与流式传输](services.md#能力协商与调用错误)。
