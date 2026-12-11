# AlonaBot 架构地图

本目录说明模块职责、允许的 import 方向与状态归属，面向要判断改动落在哪个组件的开发者。
更新时机：新增顶层包、改变包之间的依赖或状态归属时，同步修改本目录的页面和[依赖管理](../development/dependency-approval.md)的允许清单。

Core 与 SDK 共用 `github.com/AlonaBot/AlonaBot` module；官方组件使用独立仓库与 module，`tests/` 独立运行本仓 Core CLI 的端到端测试。整合发行从官方组件仓库取最新正式资产，并在 `source.json` 记录实际版本。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`modules.md`](modules.md) | 各模块的路径、职责与不负责的内容 |
| [`dependencies.md`](dependencies.md) | 模块间允许的 import 边、文件组织与依赖检查 |
| [`state-ownership.md`](state-ownership.md) | 各类持久状态的位置与所有者，含运行中的配置发布 |
| [`database-schema.md`](database-schema.md) | SQLite 数据表总览、字段作用与键约束 |
