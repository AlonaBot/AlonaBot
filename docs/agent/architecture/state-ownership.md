# 状态归属

| 状态 | 唯一所有者 |
| --- | --- |
| `<data_dir>/core.lock`、`state.sqlite`（安装、组件角色与来源、代次配置快照与校正记录、Journal、策略、secret 引用、工具策略、Agent 会话、按钮 token 映射 `button_token`、配置文件与指定及覆盖） | `internal/core` |
| `<data_dir>/logs/trace.sqlite` 与日志文件位置 | `internal/core/tracing` 单协程维护追踪、Span、位置检查点与更新水位；原文及分卷由 `internal/core/logging` 拥有。追踪查询使用独立只读连接和固定日志目录中的普通文件句柄。`internal/core/manage` 管理 HTTP 游标和实时连接。只有位置重建推进日志位置修复代次，常规保留和关联更新保持游标有效。 |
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

Core 的事件队列在内存中，日志保存消息摘要，运行期回复数据库保存消息键、前缀和提及。Core 不维护完整消息链历史。`state.sqlite` 中的组件会话历史按原文保存和返回组件提交的 JSON，对其中自存的消息链不做迁移。组件自管的 SQLite、KV 或文件也可能保存消息链。

升级后，SDK 读取旧的原生链 JSON（`type/value`）时会忽略文本中的 `Format` 字段并保留正文、实体和嵌套片段。旧二进制 Protobuf 链同样保留其余字段，原先由平台解析的正文按字面文本读取。重发保存过的类型化扩展时，先用扩展定义的 `Decode` 读取，再用 `Segment` 按当前 Schema 编码。组件若另存了 Protobuf JSON，需要在严格解码前移除旧 `format` 属性。
