# 协议版本与能力协商

本页说明组件与 Core 如何判断能否互相通信，面向打包组件或排查握手失败的维护者。
更新时机：协议版本、协商规则或包清单的协议声明变化时。

修改 `.proto` 的纪律见[协议演进规则](../../standards/protocol-evolution.md)。

## 当前版本

组件协议版本为 **3.0**，与产品版本互相独立，不兼容协议 2.0。

- 插件、Adapter、Agent 和带后台进程的 WebUI 都要匹配主版本 3。
- 静态 WebUI 不握手，只校验 Admin API 主版本。
- Protobuf 包路径为 `alonabot/v1`。载荷的 `schema_version` 独立于协议版本。`core.config.patch` 写基础配置时使用版本 1，指定命名方案时使用版本 2，响应均为版本 1。详见[组件写回自己的配置](../management/components/config-updates.md#组件写回自己的配置)。

## 启动前的检查

打包工具从组件所用 SDK 的 `sdkOffer` 读取主版本和必需能力，写入包清单。Core 在安装、启动和读取路由快照之前检查清单，不匹配时不启动进程。返回的错误见[协议检查](../management/components/installation.md#协议检查)。

## 握手时的协商

握手时再按双方的实际声明核对一次：

- **主版本**必须相同，否则返回 `FAILED_PRECONDITION: protocol major version mismatch`。拒绝帧使用对方的主版本，让旧 SDK 也能解码。
- **次版本**取双方支持的较小值，之后每一帧都使用它。
- **能力**按名称和版本精确匹配，结果取交集。任一方的必需能力不在交集中时，握手失败。

| 能力 | 版本 | 用途 |
| --- | --- | --- |
| `http_listener` | 1 | 组件提供 HTTP 路由 |
| `service_discover` | 1 | [发现服务](services.md#服务发现) |
| `service_reentrant` | 1 | [重入](services.md#受控回调重入) |
| `service_stream` | 1 | [流式服务](services.md#通用流式服务) |

服务能力缺失时的错误见[能力协商与调用错误](services.md#能力协商与调用错误)。
