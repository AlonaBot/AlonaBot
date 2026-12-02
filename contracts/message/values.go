// Package message 定义 Core 与 SDK 共用的字符串取值契约。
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
)
