# AlonaBot 术语表

本表是项目领域词的唯一出处：代码命名、注释和文档都使用这里的叫法，同一个概念只用一个名字。新概念先在相关指南或协议定义中确定名字，再补进本表，然后进入代码。英文版见 [Glossary](../../en/concepts/glossary.md)。

| 术语 | 含义 |
| --- | --- |
| Core / 插件（Plugin） | 宿主进程 / 独立进程运行的插件 |
| Adapter、Adapter 实例（Instance） | 平台适配器 / 一个已配置的平台账号接入 |
| Session | Core 与一个插件进程之间的一次认证连接 |
| Generation（代次） | 插件程序、配置与数据的一次已提交组合 |
| 官方组件、预装组件 | ID 与独立仓库来源登记在 `official.yaml` 的组件 / 其中登记在 `preinstall.yaml`、随整合发行收录并在首次启动时安装启用的组件 |
| Target、Actor | 发送目标 / 事件触发者，定义见 [identity.proto](../../../contracts/proto/alonabot/v1/identity.proto) |
| Route、Handler、Hook | 插件注册的路由 / 处理函数 / 收发前后的拦截点 |
| MessageChain、Segment | 一次逻辑发送的消息 / 其中的片段 |
| 消息摘要 / message summary | 日志中描述一条消息或事件的单行文本，不含媒体数据 |
| MediaRef、IncomingMedia、Grant | 已上传媒体的引用 / 入站媒体描述 / 签发给其他 Session 的读权限 |
| Pending、Active | 待激活的配置或代次 / 当前生效的代次 |
| Budget、Deadline | 准入字节预算 / 绝对截止时刻 |
| 候选（Candidate） | 程序更新、显式重载或需要重启的配置变化过程中尚未提交的代次：复制出的受管数据库和用它启动的新 Session。提交后成为 Active；提交前失败则丢弃，用旧代次恢复运行。流程见[设计导读](state-generations.md#状态代次与更新) |
| Journal | Core 在 `state.sqlite` 中为一次候选操作保存的身份、阶段和资源引用，准备、清理和崩溃后的恢复都依据它进行。见 [`internal/core/journal`](../../../internal/core/journal) |
