# 状态归属

| 状态 | 唯一所有者 |
| --- | --- |
| `<data_dir>/core.lock`、`state.sqlite`（安装、组件角色与来源、代次配置快照与校正记录、Journal、策略、secret 引用、工具策略、Agent 会话、按钮 token 映射 `button_token`、配置文件与指定及覆盖） | `internal/core` |
| 组件当前运行槽、退出证据、操作队列及管理和遥测投影 | `internal/core/runtime`。槽在取得监听器或进程资源时登记。退出须确认 SDK 入口返回，或领头进程已回收且整棵树已清空。资源全部归还后才能替换运行槽。 |
| 单次组件候选、数据库和 PREPARED Session | `internal/core/journal` 按单次操作准备并登记资源。提交前由 Journal 中止和回收。状态库原子发布 Active 后，`internal/core/runtime` 接收候选的真实进程和 Session 结果。 |
| WebUI 组件、组件图标与配置示例图片（不可变包目录） | `internal/core` 只读提供；内容归组件发布者 |
| 官方 WebUI 的主题、语言与侧栏偏好（按源保存于 `localStorage`） | `alonabot-webui` 的浏览器端 |
| `<plugins>/<id>/runtime.lock`、插件受管 DB 连接 | 插件进程内的 `sdk` |
| 插件业务数据（受管 SQLite 候选文件） | 插件；Core 只负责候选复制与准入 |
| `_alonabot_kv` | `contracts/kv` 定义表结构与键值约束，`sdk/sqlitedb` 初始化，插件经 `sdk/kv` 管理键值。表随受管 SQLite 处理。 |
| `<data_dir>/toolchain/`、`<data_dir>/cache/`（源码构建的 Go 工具链与 GOCACHE、GOMODCACHE 等缓存） | `internal/core/manage` |
| `<data_dir>/plugin_data/<id>/` | `internal/core/runtime` 在启动时创建并下发路径（离线 `test` 由 CLI 准备临时目录），`internal/core/manage` 清理；文件由插件管理 |
| 插件自管的外部数据（外部数据库、框架外文件） | 插件；Core 不创建、不校验、不备份 |
