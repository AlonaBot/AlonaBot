# 日志摘要与详情

每条日志正文（包括 DEBUG）用自然语言说明发生了什么，直接包含组件或路由、状态变化与失败原因。结构化字段用于筛选和关联。正文已包含的错误在控制台只显示一次。

Core 控制台在 INFO、DEBUG 隐去源码位置，WARN 及以上保留。如需查看完整的结构化字段、Trace、源码位置和错误，可读取日志文件或查询管理 API。新写入的日志以 JSON 行保存完整管理 API Record（`time`、`level`、`source`、`message`、`attrs`、`trace_id`），控制台格式与文件格式独立。历史查询同时读取既有文本记录和新 JSON 记录，保留来源、级别及 Trace 筛选。`--log-format=json` 继续提供完整结构化 stderr。INFO 记录接入、处理、发送及休眠唤醒摘要，内部事务与中间状态为 DEBUG；正文、模型输入输出、工具参数和凭据沿用现有保护规则。运行期 `runtime/reply.sqlite` 只保存本次 Session 的回复修饰关联，启动时清理旧运行数据，Session 结束时删除对应行。

消息摘要由 Core 统一生成，来源标签为 `Adpt:<adapter_id>/<instance_id>`。入站私聊显示 `private Alice(111) → hello`，群聊显示 `group 测试群(7890) · Alice(111) → hello`；话题附带 `thread <ID>`。群名优先使用事件显示名，缺省时读取会话目录；缺少名称只显示 ID。出站成功以 `←` 显示会话与内容，失败以 WARN 保留原因；编辑、撤回、成员进出、回应和按钮点击也生成一行摘要。标准按钮点击载荷没有标签，摘要显示 `clicked button`。

`core_config.json` 的 `log.message_content` 默认为 `true`。`GET /api/v2/logs/message-content` 返回 `{"message_content":true}`；`PUT` 提交 `{"message_content":false}`，保存后立即生效，无需重启。缺少字段、null 或非布尔值返回 400。关闭后文字和 Markdown 仅显示 `[text 23 chars]`（原文 rune 数），媒体占位保持不变。开启时全部文字共用 80 个 rune 的展示预算，超出显示 `…`；换行显示为 `⏎`，其他控制字符去除。URL 和 data URL 显示为 `[url]`；媒体只显示 `[image]`、`[voice 3s]`、`[video]`、`[file name.pdf]`、`[buttons×2]`、`[reply]`、`[@name]`、`[forward×2]` 或 `[extension]`，省略媒体来源、base64、引用快照及扩展载荷。

组件各启动路径统一记录一条 INFO：`Component alonabot-agent-official started (v0.4.0, PID 84820)`。代次、启动方式留在结构化字段，状态转换为 DEBUG。首次生成管理令牌时输出数据目录和令牌文件完整路径；后续启动显示管理地址与监听地址。
