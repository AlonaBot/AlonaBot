# 状态、代次与更新

## 状态归属

Core 的元数据（安装、代次、策略、配置文件等）在 `state.sqlite`，只有 Core 读写；每个插件的业务数据在自己的受管 SQLite 里，由插件读写；Core 负责复制候选和准入，并为管理界面提供浏览、导出和清空。完整清单见[架构地图「状态归属」](../architecture/state-ownership.md#状态归属)。

## 代次（Generation）

一次已提交的「程序 + 初始配置 + 数据」组合。程序更新、显式重载和需要重启的配置变化通过候选代次完成（[`internal/core/journal`](../../../internal/core/journal)、[`internal/core/candidate`](../../../internal/core/candidate)）：

1. 停止旧进程并确认进程树退出，把受管数据库复制成候选。
2. 用候选启动新 Session，走到 `PREPARED`。
3. 在唯一的提交点，同一事务内切换 Active 代次并记录 COMMITTED，然后激活。
4. 提交前任何一步失败，丢弃候选并用旧代次恢复运行；提交后失败则保留新代次，标为 Degraded 供诊断。

## 动态操作目录与路由快照

动态操作目录与 Router 的已提交路由快照共用代次归属。同代次休眠及恢复保留声明。撤销快照、停用和卸载清除目录，新提交代次从自己的 Session 接收声明。提交前的候选失败沿用原快照，恢复旧代次时保留此前的声明。

停用候选只完成生命周期，激活前即发布业务装配已取消，避免同步请求占住停止排空。Session 解绑后，仍在途的确认只读同代次快照；代次已切换则返回 UNAVAILABLE。

## 状态库迁移 5

状态库迁移 5 把 `profile_tool` 的 `default` 覆盖并入 `tool_policy`。同插件同名的工具和操作合并时取最严格策略（deny > confirm > allow），合并结果优先于此前的全局策略。迁移清除已合并的 `default` 行，保留其他配置文件和软卸载组件的安装引用。

## 生效配置与修订号

字段声明 `reload: hot | restart`，省略时为 `restart`。应用时比较变换、补值、校正与 Secret 解析后的有效值。热更新在当前 Session 内一次发布基础配置、Profile 视图和基础修订，在途 Context 保留原快照；混合变化通过重启使完整新配置生效。有效值相同时保留修订与进程。详见[组件配置更新](../../reference/management/config-updates.md#组件配置更新)。

普通重启、休眠唤醒与 Core 恢复读取当前确认的生效配置。回滚恢复保留代次的初始配置与数据：G1 首次使用 A、热更新为 B、再由 G2 替换后，回滚 G1 恢复 A。

## 安装

组件包先预检（受控解压、manifest 核对、平台与 build-info），再移入不可变的包目录。在线安装绑定来源仓库，用 GitHub Release 提供的摘要核验归档，之后的更新继续核对来源和身份（[`internal/core/packages`](../../../internal/core/packages)、[管理参考](../../reference/management/installation.md#组件安装)）。

## 为什么使用候选代次

更新失败时能回到一个完整、自洽的旧状态，而不是「程序是新的、数据迁移了一半」。Core 状态库的结构变化按顺序追加迁移，规则见[编码规范「版本与兼容性」](../standards/compatibility.md#版本与兼容性)。
