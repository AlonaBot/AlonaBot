# 运行时流程

本目录说明 Core 运行期间跨模块的流程：启动装配、唤醒与休眠、消息出站、配置文件解析、目录同步与组件页面资源，面向修改这些流程的贡献者。
更新时机：新增、改名或删除本目录的页面时。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`startup.md`](startup.md) | 启动与停机的步骤、组件资源入口、写请求准入与测试套件 |
| [`hibernation.md`](hibernation.md) | 唤醒、空闲停止、手动休眠、重载与调度唤醒的步骤和原因 |
| [`message-delivery.md`](message-delivery.md) | 事件排队、发送步骤、发送后的观察、平台扩展与 Adapter 操作目录 |
| [`profile-resolution.md`](profile-resolution.md) | 配置文件的选择与读取、回复修饰、修改入口与覆盖下发 |
| [`catalogs.md`](catalogs.md) | 命令菜单同步与工具目录 |
| [`components.md`](components.md) | 组件页面、图标、示例图片、更新日志与资源目录 |
