# AlonaBot 架构地图

本目录说明模块职责、允许的 import 方向与状态归属，面向要判断改动落在哪个组件的开发者。
更新时机：新增顶层包、改变包之间的依赖或状态归属时，同步修改本目录的页面和[依赖管理](../development/dependency-approval.md)的允许清单。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`modules.md`](modules.md) | 各模块的路径、职责与不负责的内容 |
| [`dependencies.md`](dependencies.md) | 模块间允许与禁止的 import 边及依赖检查 |
| [`state-ownership.md`](state-ownership.md) | 各类持久状态的位置与所有者，含运行中的配置发布 |
| [`database-schema.md`](database-schema.md) | 三个 SQLite 文件中的全部数据表及所属包 |
| [`observability.md`](observability.md) | 调用追踪、诊断包、资源遥测与调试事件注入 |
| [`runtime/`](runtime/README.md) | 启动、休眠、消息出站、配置文件解析、目录与组件页面等运行时流程 |
