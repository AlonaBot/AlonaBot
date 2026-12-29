# 运行时流程

本目录说明 Core 运行期间跨模块的流程：启动装配、唤醒与休眠、消息出站、配置文件解析、目录同步与组件页面资源，面向修改这些流程的贡献者。
更新时机：新增、改名或删除本目录的页面时。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`startup.md`](startup.md) | CLI 与库模式的启动装配、资源入口、HTTP 与插件 RPC与测试 Harness |
| [`hibernation.md`](hibernation.md) | 唤醒、空闲停止、手动休眠、重载与调度唤醒的步骤和原因 |
| [`message-delivery.md`](message-delivery.md) | 出站格式预检、Hook 改链校验、AfterSend、原生资源定义与 Adapter 操作目录 |
| [`profile-resolution.md`](profile-resolution.md) | 配置文件快照、读取方、回复修饰、会话访问与覆盖下发 |
| [`catalogs.md`](catalogs.md) | 命令菜单同步与工具目录 |
| [`components.md`](components.md) | 组件页面与组件资源校验 |
