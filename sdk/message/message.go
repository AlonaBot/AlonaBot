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

// EntityType 指定富文本实体的语义。
type EntityType = native.EntityType

// TextEntity 指定 UTF-16 码元区间及该实体需要的可选属性。
type TextEntity = native.TextEntity

// TextSegment holds text with optional rich-text entities.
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

// MarkdownSegment holds CommonMark content with support for strikethrough.
type MarkdownSegment = native.MarkdownSegment

const (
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

// Text creates a plain-text segment.
//
//	text := message.Text("Hello")
func Text(s string) TextSegment { return native.Text(s) }

// ImageURL creates an image segment from an HTTPS URL.
//
//	image := message.ImageURL("https://example.com/photo.png")
func ImageURL(httpsURL string) ImageSegment { return native.ImageURL(httpsURL) }

// VideoURL creates a video segment from an HTTPS URL.
//
//	video := message.VideoURL("https://example.com/clip.mp4")
func VideoURL(httpsURL string) VideoSegment { return native.VideoURL(httpsURL) }

// FileURL creates a file segment from an HTTPS URL and a display filename.
//
//	file := message.FileURL("https://example.com/guide.pdf", "guide.pdf")
func FileURL(httpsURL, filename string) FileSegment { return native.FileURL(httpsURL, filename) }

// Image creates an image segment from a media source.
//
//	image := message.Image(message.MediaSource{HTTPSURL: "https://example.com/photo.png"})
func Image(src MediaSource) ImageSegment { return native.Image(src) }

// Video creates a video segment from a media source.
//
//	video := message.Video(message.MediaSource{HTTPSURL: "https://example.com/clip.mp4"})
func Video(src MediaSource) VideoSegment { return native.Video(src) }

// File creates a file segment from a media source and a display filename.
//
//	file := message.File(message.MediaSource{HTTPSURL: "https://example.com/guide.pdf"}, "guide.pdf")
func File(src MediaSource, filename string) FileSegment { return native.File(src, filename) }

// Mention creates a mention of a platform user.
//
//	mention := message.Mention("12345")
func Mention(externalUserID string) MentionSegment { return native.Mention(externalUserID) }

// Quote creates a reference to the message identified by ref.
//
//	quote := message.Quote(ref)
func Quote(ref string) ReferenceSegment { return native.Quote(ref) }

// Voice creates a voice segment from a media source.
//
//	voice := message.Voice(message.MediaSource{HTTPSURL: "https://example.com/note.ogg"})
func Voice(src MediaSource) VoiceSegment { return native.Voice(src) }

// VoiceURL creates a voice segment from an HTTPS URL.
//
//	voice := message.VoiceURL("https://example.com/note.ogg")
func VoiceURL(httpsURL string) VoiceSegment { return native.VoiceURL(httpsURL) }

// Forward creates a combined forward in the order of items.
//
//	forward := message.Forward(message.ForwardItem{Chain: message.Chain{message.Text("Hello")}})
func Forward(items ...ForwardItem) ForwardSegment { return native.Forward(items...) }

// Markdown creates a CommonMark segment with support for strikethrough.
//
//	content := message.Markdown("**Ready**")
//
// Sending or editing requires a target instance that supports message.markdown.
// Core renders the content to rich text and rejects content it cannot represent
// with text entities, such as Markdown images or raw HTML.
func Markdown(content string) MarkdownSegment { return native.Markdown(content) }
