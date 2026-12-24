package message

const standardFormatVersion uint32 = 1

// FormatKey identifies a standard or extension format by name and version.
type FormatKey struct {
	Name    string
	Version uint32
}

// StandardFormat names a built-in segment format.
type StandardFormat string

const (
	// StandardText identifies text with optional rich-text entities.
	StandardText StandardFormat = "text"
	// StandardMarkdown identifies CommonMark text.
	StandardMarkdown StandardFormat = "markdown"
	// StandardMention identifies a user mention.
	StandardMention StandardFormat = "mention"
	// StandardImage identifies an image.
	StandardImage StandardFormat = "image"
	// StandardVideo identifies a video.
	StandardVideo StandardFormat = "video"
	// StandardVoice identifies a voice recording.
	StandardVoice StandardFormat = "voice"
	// StandardFile identifies a file.
	StandardFile StandardFormat = "file"
	// StandardQuote identifies a quoted message reference.
	StandardQuote StandardFormat = "quote"
	// StandardForward identifies a combined forward.
	StandardForward StandardFormat = "forward"
	// StandardButtons identifies attached button rows.
	StandardButtons StandardFormat = "buttons"
)

// Key returns the standard format name at version 1.
func (f StandardFormat) Key() FormatKey {
	return FormatKey{Name: string(f), Version: standardFormatVersion}
}
