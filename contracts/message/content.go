package message

import (
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/markdown"
)

// Content 允许消息链或单个片段作为发送与自动回复内容。
type Content interface{ content() Chain }

// Segment 限定消息链中由本包提供的片段。
type Segment interface {
	Content
	segment()
}

// Chain 按顺序组成一次逻辑发送，空链表示没有内容。
type Chain []Segment

// content 保留链的长度与顺序，nil 仍为 nil。
func (c Chain) content() Chain { return c }

// Text 依次拼接全部文本片段，跳过其他片段。
func (c Chain) Text() string {
	var out strings.Builder
	for _, s := range c {
		switch text := s.(type) {
		case TextSegment:
			out.WriteString(text.Text)
		case MarkdownSegment:
			out.WriteString(text.Content)
		}
	}
	return out.String()
}

// GetSegments 按原顺序筛选指定类型的片段，返回独立切片；没有匹配时返回空切片。
func (c Chain) GetSegments[T Segment]() []T {
	segments := make([]T, 0)
	for _, segment := range c {
		if value, ok := segment.(T); ok {
			segments = append(segments, value)
		}
	}
	return segments
}

// EntityType 指定富文本实体的语义。
type EntityType int

const (
	EntityBold                 EntityType = iota + 1 // 粗体。
	EntityItalic                                     // 斜体。
	EntityUnderline                                  // 下划线。
	EntityStrikethrough                              // 删除线。
	EntitySpoiler                                    // 剧透遮盖。
	EntityCode                                       // 行内代码。
	EntityPre                                        // 代码块。
	EntityTextLink                                   // 文本链接。
	EntityTextMention                                // 文本提及。
	EntityBlockquote                                 // 引用。
	EntityExpandableBlockquote                       // 可折叠引用。
)

// TextEntity 指定 UTF-16 码元区间及该实体需要的可选属性。
type TextEntity struct {
	Type                          EntityType
	OffsetUTF16, LengthUTF16      uint32
	URL, Language, ExternalUserID string
}

// MarkdownOrigin 保存 Core 写入的格式归属；零值表示普通文本。
type MarkdownOrigin struct{ coreMarkdown bool }

// TextSegment 保存文本及可选的富文本实体。
type TextSegment struct {
	MarkdownOrigin `json:"-"` // 由 Core 渲染后随 protobuf 往返，不对原生 JSON 暴露。

	Text     string
	Entities []TextEntity
}

// ImageSegment 保存图片来源及可选说明。
type ImageSegment struct {
	Source          MediaSource
	Alt, Caption    string
	CaptionEntities []TextEntity `json:",omitempty"` // 偏移相对 Caption，单位为 UTF-16 码元。
}

// VideoSegment 保存视频来源，Duration 为零表示未知。
type VideoSegment struct {
	Source          MediaSource
	Duration        time.Duration
	Caption         string
	CaptionEntities []TextEntity `json:",omitempty"` // 偏移相对 Caption，单位为 UTF-16 码元。
}

// VoiceSegment 保存语音来源，Duration 为零表示未知。
type VoiceSegment struct {
	Source          MediaSource
	Duration        time.Duration
	Caption         string
	CaptionEntities []TextEntity `json:",omitempty"` // 偏移相对 Caption，单位为 UTF-16 码元。
}

// FileSegment 保存文件来源和展示元数据，Filename 不包含路径。
type FileSegment struct {
	Source                  MediaSource
	Filename, MIME, Caption string
	CaptionEntities         []TextEntity `json:",omitempty"` // 偏移相对 Caption，单位为 UTF-16 码元。
}

// MentionSegment 指定平台用户，Display 为空时由平台选择展示文本。
type MentionSegment struct{ ExternalUserID, Display string }

// ReferenceSegment 通过句柄引用消息，实例省略时由 Core 补齐。
type ReferenceSegment struct {
	referenceOrigin
	Ref      string
	Snapshot *ForwardItem // 可选的同目标入站快照；nil 表示未提供，发送时省略。
}

// ForwardSource 保存转发条目的可选来源展示信息。
type ForwardSource struct{ DisplayName, ExternalUserID string }

// ForwardItem 保存一条转发的来源与消息内容。
type ForwardItem struct {
	OccurredAt        time.Time // 零值表示平台未提供时间。
	Source            *ForwardSource
	Chain             Chain
	PlatformMessageID string // 与 Chain 恰有一个，引用同一会话的已有消息。
}

// ForwardSegment 保存有序转发条目，或入站的平台转发标识。
type ForwardSegment struct {
	Items             []ForwardItem
	PlatformForwardID string // 只在入站读取时出现。
}

// Text 构造普通文本片段。
func Text(s string) TextSegment { return TextSegment{Text: s} }

// ImageURL 构造 HTTPS 图片片段。
func ImageURL(httpsURL string) ImageSegment { return Image(MediaSource{HTTPSURL: httpsURL}) }

// VideoURL 构造 HTTPS 视频片段。
func VideoURL(httpsURL string) VideoSegment { return Video(MediaSource{HTTPSURL: httpsURL}) }

// FileURL 构造 HTTPS 文件片段。
func FileURL(httpsURL, filename string) FileSegment {
	return File(MediaSource{HTTPSURL: httpsURL}, filename)
}

// Image 构造指定来源的图片片段。
func Image(src MediaSource) ImageSegment { return ImageSegment{Source: src} }

// Video 构造指定来源的视频片段。
func Video(src MediaSource) VideoSegment { return VideoSegment{Source: src} }

// File 构造指定来源和展示名称的文件片段。
func File(src MediaSource, filename string) FileSegment {
	return FileSegment{Source: src, Filename: filename}
}

// Mention 构造用户提及片段。
func Mention(externalUserID string) MentionSegment {
	return MentionSegment{ExternalUserID: externalUserID}
}

// Quote 构造引用指定消息的片段。
func Quote(ref string) ReferenceSegment { return ReferenceSegment{Ref: ref} }

// segment 将 TextSegment 限定为本包定义的消息片段。
func (s TextSegment) segment() {}

// content 将该片段作为单段消息链返回。
func (s TextSegment) content() Chain { return Chain{s} }

// segment 将 ImageSegment 限定为本包定义的消息片段。
func (s ImageSegment) segment() {}

// content 将该片段作为单段消息链返回。
func (s ImageSegment) content() Chain { return Chain{s} }

// segment 将 VideoSegment 限定为本包定义的消息片段。
func (s VideoSegment) segment() {}

// content 将该片段作为单段消息链返回。
func (s VideoSegment) content() Chain { return Chain{s} }

// segment 将 FileSegment 限定为本包定义的消息片段。
func (s FileSegment) segment() {}

// content 将该片段作为单段消息链返回。
func (s FileSegment) content() Chain { return Chain{s} }

// segment 将 MentionSegment 限定为本包定义的消息片段。
func (s MentionSegment) segment() {}

// content 将该片段作为单段消息链返回。
func (s MentionSegment) content() Chain { return Chain{s} }

// segment 将 ReferenceSegment 限定为本包定义的消息片段。
func (s ReferenceSegment) segment() {}

// content 将该片段作为单段消息链返回。
func (s ReferenceSegment) content() Chain { return Chain{s} }

// segment 将 ForwardSegment 限定为本包定义的消息片段。
func (s ForwardSegment) segment() {}

// content 将该片段作为单段消息链返回。
func (s ForwardSegment) content() Chain { return Chain{s} }

// segment 将 ButtonsSegment 限定为本包定义的消息片段。
func (s ButtonsSegment) segment() {}

// content 将该片段作为单段消息链返回。
func (s ButtonsSegment) content() Chain { return Chain{s} }

// segment 将 ExtensionSegment 限定为本包定义的消息片段。
func (s ExtensionSegment) segment() {}

// content 将该片段作为单段消息链返回。
func (s ExtensionSegment) content() Chain { return Chain{s} }

// Voice 构造指定来源的语音片段。
func Voice(src MediaSource) VoiceSegment { return VoiceSegment{Source: src} }

// VoiceURL 构造 HTTPS 语音片段。
func VoiceURL(httpsURL string) VoiceSegment { return Voice(MediaSource{HTTPSURL: httpsURL}) }

// Forward 按顺序构造合并转发片段。
func Forward(items ...ForwardItem) ForwardSegment { return ForwardSegment{Items: items} }

// segment 将 VoiceSegment 限定为本包定义的消息片段。
func (s VoiceSegment) segment() {}

// content 将该片段作为单段消息链返回。
func (s VoiceSegment) content() Chain { return Chain{s} }

// MarkdownSegment 保存通用 CommonMark 与删除线正文。
type MarkdownSegment struct{ Content string }

// Markdown 构造通用 Markdown 片段。
func Markdown(content string) MarkdownSegment { return MarkdownSegment{Content: content} }

// PlainText 显式转换为保留段落、列表、引用和链接的普通文本。
func (m MarkdownSegment) PlainText() TextSegment {
	return TextSegment{Text: markdown.PlainText(m.Content)}
}

// segment 将 MarkdownSegment 限定为本包定义的消息片段。
func (m MarkdownSegment) segment() {}

// content 将该片段作为单段消息链返回。
func (m MarkdownSegment) content() Chain { return Chain{m} }
