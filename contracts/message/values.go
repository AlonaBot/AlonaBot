// Package message 定义 Core 与 SDK 共用的消息片段、原生资源和字符串取值契约。
//
// Chain 的 JSON 编解码保留具体片段类型；Protobuf 转换连接协议消息与原生模型。
// 资源注解标识扩展 Schema 中的媒体、引用、按钮和消息链，定位与校验由 contracts/validate 负责。
package message

// CommandResult 记录命令调用的执行结果。
type CommandResult string

const (
	// CommandOK 表示调用成功。
	CommandOK CommandResult = "ok"
	// CommandError 表示调用失败。
	CommandError CommandResult = "error"
	// CommandDenied 表示权限拒绝。
	CommandDenied CommandResult = "denied"
)

// MediaSourceName 指定格式支持的媒体来源。
type MediaSourceName string

const (
	// SourceHTTPSURL 读取 HTTPS 地址。
	SourceHTTPSURL MediaSourceName = "https_url"
	// SourceMediaRef 读取受管媒体。
	SourceMediaRef MediaSourceName = "media_ref"
	// SourceIncoming 读取入站媒体。
	SourceIncoming MediaSourceName = "incoming"
	// SourceInlineBase64 读取内联媒体。
	SourceInlineBase64 MediaSourceName = "inline_base64"
	// SourcePlatformFile 读取平台文件。
	SourcePlatformFile MediaSourceName = "platform_file"
	// SourceAttachment 引用 send_message 工具中的入站附件。
	SourceAttachment MediaSourceName = "attachment"
	// SourceLocalPath 引用 send_message 工具中的本地文件路径。
	SourceLocalPath MediaSourceName = "local_path"
)
