// Package message 提供 SDK 的消息、事件、定义与发送结果类型。
package message

import native "github.com/AlonaBot/AlonaBot/contracts/message"

// Content 允许消息链或单个片段作为发送与自动回复内容。
type Content = native.Content

// Segment 限定消息链中由本包提供的片段。
type Segment = native.Segment

// Chain holds the segments of a message in order.
//
//	images := chain.GetSegments[message.ImageSegment]()
//
// GetSegments filters the chain locally and returns an empty slice if no segments match.
type Chain = native.Chain

// TextFormat 指定文本的标记格式，零值表示未指定。
type TextFormat = native.TextFormat

// EntityType 指定富文本实体的语义。
type EntityType = native.EntityType

// TextEntity 指定 UTF-16 码元区间及该实体需要的可选属性。
type TextEntity = native.TextEntity

// TextSegment 保存普通文本或带实体、标记格式的文本。
type TextSegment = native.TextSegment

// ImageSegment 保存图片来源及可选说明。
type ImageSegment = native.ImageSegment

// VideoSegment 保存视频来源，Duration 为零表示未知。
type VideoSegment = native.VideoSegment

// VoiceSegment 保存语音来源，Duration 为零表示未知。
type VoiceSegment = native.VoiceSegment

// FileSegment 保存文件来源和展示元数据，Filename 不包含路径。
type FileSegment = native.FileSegment

// MentionSegment 指定平台用户，Display 为空时由平台选择展示文本。
type MentionSegment = native.MentionSegment

// ReferenceSegment 通过句柄引用消息，实例省略时由 Core 补齐。
type ReferenceSegment = native.ReferenceSegment

// ForwardSource 保存转发条目的可选来源展示信息。
type ForwardSource = native.ForwardSource

// ForwardItem 保存一条转发的来源与消息内容。
type ForwardItem = native.ForwardItem

// ForwardSegment 保存有序转发条目，或入站的平台转发标识。
type ForwardSegment = native.ForwardSegment

// MarkdownSegment 保存通用 CommonMark 与删除线正文。
type MarkdownSegment = native.MarkdownSegment

const (
	// FormatPlain 指定普通文本格式。
	FormatPlain = native.FormatPlain
	// FormatMarkdown 指定平台原生 Markdown 格式。
	FormatMarkdown = native.FormatMarkdown
	// EntityBold 标记粗体。
	EntityBold = native.EntityBold
	// EntityItalic 标记斜体。
	EntityItalic = native.EntityItalic
	// EntityUnderline 标记下划线。
	EntityUnderline = native.EntityUnderline
	// EntityStrikethrough 标记删除线。
	EntityStrikethrough = native.EntityStrikethrough
	// EntitySpoiler 标记剧透遮盖。
	EntitySpoiler = native.EntitySpoiler
	// EntityCode 标记行内代码。
	EntityCode = native.EntityCode
	// EntityPre 标记代码块。
	EntityPre = native.EntityPre
	// EntityTextLink 标记文本链接。
	EntityTextLink = native.EntityTextLink
	// EntityTextMention 标记文本提及。
	EntityTextMention = native.EntityTextMention
)

// Text 构造普通文本片段。
func Text(s string) Segment { return native.Text(s) }

// ImageURL 构造 HTTPS 图片片段。
func ImageURL(httpsURL string) Segment { return native.ImageURL(httpsURL) }

// VideoURL 构造 HTTPS 视频片段。
func VideoURL(httpsURL string) Segment { return native.VideoURL(httpsURL) }

// FileURL 构造 HTTPS 文件片段。
func FileURL(httpsURL, filename string) Segment { return native.FileURL(httpsURL, filename) }

// Image 构造指定来源的图片片段。
func Image(src MediaSource) Segment { return native.Image(src) }

// Video 构造指定来源的视频片段。
func Video(src MediaSource) Segment { return native.Video(src) }

// File 构造指定来源和展示名称的文件片段。
func File(src MediaSource, filename string) Segment { return native.File(src, filename) }

// Mention 构造用户提及片段。
func Mention(externalUserID string) Segment { return native.Mention(externalUserID) }

// Quote 构造引用指定消息的片段。
func Quote(ref string) Segment { return native.Quote(ref) }

// Voice 构造指定来源的语音片段。
func Voice(src MediaSource) Segment { return native.Voice(src) }

// VoiceURL 构造 HTTPS 语音片段。
func VoiceURL(httpsURL string) Segment { return native.VoiceURL(httpsURL) }

// Forward 按顺序构造合并转发片段。
func Forward(items ...ForwardItem) Segment { return native.Forward(items...) }

// Markdown 构造通用 Markdown 片段。
func Markdown(content string) MarkdownSegment { return native.Markdown(content) }
