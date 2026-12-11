# 未发布

## Added

- 组件开发者可用 `sdk/message` 的常量匹配消息发送能力、会话场景，以及 `send_message` 的媒体来源和 part 字段 ([#436](https://github.com/AlonaBot/AlonaBot/pull/436))。

## Changed

- 工具策略接口 `GET /api/v2/tools/policies` 在缺少默认策略声明时返回 `default: "unknown"`；接口调用方应将其展示为未声明，`override: "inherit"` 继续表示未设置覆盖。
- 命中的路径命令完成后仅记录一条 INFO 汇总，其他匹配器及未命中的处理器使用 DEBUG，错误与权限拒绝保留 WARN。

## Fixed

- 休眠插件在 Core 重启后保留休眠状态、本地化命令目录和动态操作声明，未来调度到期时按需唤醒；离线改为常驻策略时会正常启动，损坏的包资源会记录具体故障。
