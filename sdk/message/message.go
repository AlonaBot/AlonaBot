// Package message builds message segments and exposes the events and receipts used by the SDK.
//
// Combine segments in a [Chain] for sending, read incoming messages through [Event], and inspect [SendResult] for confirmed message references. Use [SID] and [ParseSID] to identify chats, and [ExtensionFormat] for platform-specific segments.
//
// See [Message content].
//
// [Message content]: https://alonabot.github.io/en/docs/reference/events#message-content
package message

import native "github.com/AlonaBot/AlonaBot/contracts/message"

// Content accepts a [Chain] or a single [Segment] as send or reply content.
type Content = native.Content

// Segment is the set of message parts that can appear in a [Chain].
type Segment = native.Segment

// Chain holds the segments of a message in order.
//
//	images := chain.GetSegments[message.ImageSegment]()
//
// GetSegments filters the chain locally and returns an empty slice if no segments match.
type Chain = native.Chain

// EntityType identifies a rich-text annotation.
type EntityType = native.EntityType

// TextEntity annotates a span measured in UTF-16 code units with optional attributes for its type.
type TextEntity = native.TextEntity

// TextSegment holds text with optional rich-text entities.
type TextSegment = native.TextSegment

// ImageSegment carries an image source and an optional caption.
// CaptionEntities uses UTF-16 offsets into Caption. Adapters must return UNSUPPORTED if they cannot preserve the formatting.
type ImageSegment = native.ImageSegment

// VideoSegment carries a video source. A zero Duration means unknown.
// CaptionEntities uses UTF-16 offsets into Caption. Adapters must return UNSUPPORTED if they cannot preserve the formatting.
type VideoSegment = native.VideoSegment

// VoiceSegment carries an audio source. A zero Duration means unknown.
// CaptionEntities uses UTF-16 offsets into Caption. Adapters must return UNSUPPORTED if they cannot preserve the formatting.
type VoiceSegment = native.VoiceSegment

// FileSegment carries a file source and display metadata. Filename is a name without a path.
// CaptionEntities uses UTF-16 offsets into Caption. Adapters must return UNSUPPORTED if they cannot preserve the formatting.
type FileSegment = native.FileSegment

// MentionSegment identifies a platform user. An empty Display lets the platform choose the visible text.
type MentionSegment = native.MentionSegment

// ReferenceSegment quotes a message. Its public Ref includes the adapter
// instance, chat, any topic, and platform message ID.
type ReferenceSegment = native.ReferenceSegment

// ForwardSource contains optional display details about the origin of a forward item.
type ForwardSource = native.ForwardSource

// ForwardItem carries one forwarded entry with its source and content.
type ForwardItem = native.ForwardItem

// ForwardSegment carries ordered forward items or an inbound platform forward ID.
type ForwardSegment = native.ForwardSegment

// MarkdownSegment holds CommonMark content with support for strikethrough.
type MarkdownSegment = native.MarkdownSegment

const (
	// EntityBold marks bold text.
	EntityBold = native.EntityBold
	// EntityItalic marks italic text.
	EntityItalic = native.EntityItalic
	// EntityUnderline marks underlined text.
	EntityUnderline = native.EntityUnderline
	// EntityStrikethrough marks struck-through text.
	EntityStrikethrough = native.EntityStrikethrough
	// EntitySpoiler marks hidden spoiler text.
	EntitySpoiler = native.EntitySpoiler
	// EntityCode marks inline code.
	EntityCode = native.EntityCode
	// EntityPre marks a code block.
	EntityPre = native.EntityPre
	// EntityTextLink links a span to a URL.
	EntityTextLink = native.EntityTextLink
	// EntityTextMention links a span to a platform user.
	EntityTextMention = native.EntityTextMention
	// EntityBlockquote marks a quotation.
	EntityBlockquote = native.EntityBlockquote
	// EntityExpandableBlockquote marks a quotation that readers can expand.
	EntityExpandableBlockquote = native.EntityExpandableBlockquote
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
//	quote := message.Quote(message.Ref(c.Session(), platformMessageID))
//
// Use a full reference from [Ref], [Event.Ref] or [SendResult.Ref]. The SDK
// rejects a malformed reference, including a missing instance, on send with
// INVALID_ARGUMENT.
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
// Build a digest from new message chains.
//
//	digest := message.Forward(
//		message.ForwardItem{Chain: message.Chain{message.Text("Import completed.")}},
//		message.ForwardItem{Chain: message.Chain{message.Text("3 records need review.")}},
//	)
//
// Forward existing messages by their platform IDs to the same chat.
//
//	digest := message.Forward(
//		message.ForwardItem{PlatformMessageID: firstID},
//		message.ForwardItem{PlatformMessageID: secondID},
//	)
//
// See [Read forwarded messages].
//
// [Read forwarded messages]: https://alonabot.github.io/en/docs/advanced/media#forwarded-messages
func Forward(items ...ForwardItem) ForwardSegment { return native.Forward(items...) }

// Markdown creates a CommonMark segment with support for strikethrough.
//
// Add emphasis to text with CommonMark.
//
//	content := message.Markdown("**Export complete.**")
//
// Keep user input as plain text in a separate segment.
//
//	content := message.Chain{
//		message.Markdown("**Submitted title:** "),
//		message.Text(title),
//	}
//
// Sending or editing requires a target instance that supports message.markdown.
// Core renders the content to rich text and rejects content it cannot represent
// with text entities, such as Markdown images or raw HTML.
//
// See [Send Markdown].
//
// [Send Markdown]: https://alonabot.github.io/en/docs/advanced/messaging#send-markdown
func Markdown(content string) MarkdownSegment { return native.Markdown(content) }
