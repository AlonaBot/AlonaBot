# AlonaBot 架构地图

负责范围：模块职责、允许的 import 方向、状态归属。行为细节见现行指南（见 [组件开发文档](https://alonabot.github.io/docs/tutorial/project)）。
更新时机：新增顶层包、改变包之间的依赖或状态归属时，同步修改本目录的页面和[依赖管理](../development/dependencies.md)的允许清单。
第一次阅读源码先看[设计导读](../concepts/README.md)；组件关系与一条消息经过 Core 的逐步演示见文档站[架构](https://alonabot.github.io/docs/internals/architecture)。

实现目录与职责如下；开发入口见[源码开发](../development/README.md)，精确行为见[组件开发文档](https://alonabot.github.io/docs/tutorial/project)。

## 本目录

- [模块与职责](modules.md)：各模块的路径、职责与不负责的内容
- [依赖方向与检查](dependencies.md)：模块间允许的 import 边、文件组织与依赖检查
- [状态归属](state-ownership.md)：各类持久状态的位置与所有者
- [数据库表结构](database-schema.md)：SQLite 数据表总览、字段作用与键约束
- [运行中的配置发布](config-publish.md)：运行中配置发布的所有者与流程
