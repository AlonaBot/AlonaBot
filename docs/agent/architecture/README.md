# AlonaBot 架构地图

本目录说明模块职责、允许的 import 方向与状态归属，面向要判断改动落在哪个组件的开发者。
更新时机：新增顶层包、改变包之间的依赖或状态归属时，同步修改本目录的页面和[依赖管理](../development/dependency-approval.md)的允许清单。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`modules.md`](modules.md) | 各模块的路径、职责与不负责的内容 |
| [`dependencies.md`](dependencies.md) | 模块间允许与禁止的 import 边及依赖检查 |
| [`state-ownership.md`](state-ownership.md) | 各类持久状态的位置与所有者，含运行中的配置发布 |
| [`database-schema.md`](database-schema.md) | SQLite 数据表总览、字段作用与键约束 |
| [`startup-assembly.md`](startup-assembly.md) | CLI 与库模式的启动装配、资源入口、管理服务接线与测试 Harness |
| [`hibernation-control.md`](hibernation-control.md) | Waker、唤醒入口、调度唤醒与空闲控制器 |
| [`message-delivery.md`](message-delivery.md) | 出站格式预检、Hook 改链校验、AfterSend 与原生资源定义 |
| [`profile-resolution.md`](profile-resolution.md) | 配置文件快照、读取方、回复修饰、会话访问与覆盖下发 |
| [`command-menu.md`](command-menu.md) | 命令菜单的刷新触发与实例 worker |
| [`component-resources.md`](component-resources.md) | 配置示例图片与组件 changelog 的校验和读取 |
| [`tool-catalog.md`](tool-catalog.md) | 工具登记、可见性与策略计算 |
| [`component-pages.md`](component-pages.md) | 组件页面声明、公共页面套件与配置页面 |
| [`adapter-operations.md`](adapter-operations.md) | Adapter 标准操作契约、资格冻结与操作目录 |
| [`debug-events.md`](debug-events.md) | 调试事件注入与 Router 观察器 |
| [`call-tracing.md`](call-tracing.md) | 调用追踪的采集、日志归属、索引恢复与保留预算 |
| [`diagnostics.md`](diagnostics.md) | 诊断包的收集、脱敏与数据来源 |
| [`telemetry.md`](telemetry.md) | Core 与组件进程资源用量的采集与读取 |
