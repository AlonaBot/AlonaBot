package message

import (
	"encoding/json"

	contractmessage "github.com/AlonaBot/AlonaBot/contracts/message"
)

// SupportStatus reports what is known about a format or a message composition.
type SupportStatus string

const (
	// SupportUnknown means that a declaration or decisive metadata is missing.
	SupportUnknown SupportStatus = "unknown"
	// SupportSupported means the adapter declares support or the preflight check passed.
	SupportSupported SupportStatus = "supported"
	// SupportUnsupported means the declaration or preflight check rejected the format or composition.
	SupportUnsupported SupportStatus = "unsupported"
)

// MediaSourceName identifies a source that a format may support.
type MediaSourceName = contractmessage.MediaSourceName

const (
	// SourceHTTPSURL identifies media at an HTTPS URL.
	SourceHTTPSURL MediaSourceName = contractmessage.SourceHTTPSURL
	// SourceMediaRef identifies media by a Core-managed token.
	SourceMediaRef MediaSourceName = contractmessage.SourceMediaRef
	// SourceIncoming identifies media from a received event.
	SourceIncoming MediaSourceName = contractmessage.SourceIncoming
	// SourceInlineBase64 identifies media embedded as base64.
	SourceInlineBase64 MediaSourceName = contractmessage.SourceInlineBase64
	// SourcePlatformFile identifies a platform file handle prepared by Core.
	SourcePlatformFile MediaSourceName = contractmessage.SourcePlatformFile
	// SourceAttachment identifies an incoming attachment in the send_message schema.
	SourceAttachment MediaSourceName = contractmessage.SourceAttachment
	// SourceLocalPath identifies a local file path in the send_message schema.
	SourceLocalPath MediaSourceName = contractmessage.SourceLocalPath
)

const (
	// PartFieldType names the send_message field that identifies a part's format.
	PartFieldType = "type"
	// PartFieldVersion names the send_message field for an extension part's schema version.
	PartFieldVersion = "version"
	// PartFieldPayload names the send_message field for an extension part's payload.
	PartFieldPayload = "payload"
)

// MessageFormat describes a standard segment or a versioned adapter extension.
type MessageFormat struct {
	Name             string            `json:"name"`    // A standard format name or the full adapter extension name.
	Version          uint32            `json:"version"` // 1 for a standard format, or the declared extension schema version.
	Status           SupportStatus     `json:"status"`  // The target's declared support. Send still checks the actual content.
	Description      string            `json:"description"`
	SchemaJSON       json.RawMessage   `json:"schema_json,omitempty"`        // Schema for a standard part or this extension's payload.
	ExampleJSON      json.RawMessage   `json:"example_json,omitempty"`       // Full send_message arguments for a standard format, or an extension payload.
	Sources          []MediaSourceName `json:"sources,omitempty"`            // SDK source names. The message tool calls incoming attachment. An empty list leaves sources unknown.
	TextLimit        *TextLimit        `json:"text_limit,omitempty"`         // Nil when no text limit is declared.
	ButtonLabelLimit *TextLimit        `json:"button_label_limit,omitempty"` // Nil when no button-label limit is declared. This limit does not apply to callback tokens.
	AdapterID        string            `json:"adapter_id,omitempty"`         // Owning adapter for an extension. Optional for standard formats.
}

// CombinationRule explains a platform composition constraint. ExampleJSON shows complete send_message arguments.
type CombinationRule struct {
	Name        string          `json:"name"`    // Stable name that preflight errors may reference.
	Formats     []string        `json:"formats"` // Standard format names or full extension names covered by the rule.
	Description string          `json:"description"`
	ExampleJSON json.RawMessage `json:"example_json,omitempty"`
}

// OutboundDescription describes standard formats, extensions and combination rules for an adapter instance.
type OutboundDescription struct {
	Formats      []MessageFormat   `json:"formats"` // Includes every standard format. Missing declarations have unknown support.
	Extensions   []MessageFormat   `json:"extensions"`
	Combinations []CombinationRule `json:"combinations"` // Advertised rules. The adapter checks the actual composition.
}

// StandardFormats returns the built-in formats with their part schemas and complete send_message examples.
// Use a target's format description to learn its actual support and limits. All statuses here start at [SupportUnknown].
// Schemas use message tool field names, including attachment for incoming media.
func StandardFormats() []MessageFormat {
	// 1. Define the shared media, text entity and button shapes used in the standard schemas.
	text := map[string]any{"type": "string"}
	object := func(properties map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	}
	array := func(items any) map[string]any { return map[string]any{"type": "array", "items": items, "minItems": 1} }
	var sources []any
	for _, sourceName := range []MediaSourceName{SourceHTTPSURL, SourceMediaRef, SourceAttachment, SourceLocalPath} {
		name := string(sourceName)
		sources = append(sources, object(map[string]any{name: text}, name))
	}
	source := map[string]any{"oneOf": sources}
	entity := object(map[string]any{
		"type":         map[string]any{"type": "integer", "enum": []EntityType{EntityBold, EntityItalic, EntityUnderline, EntityStrikethrough, EntitySpoiler, EntityCode, EntityPre, EntityTextLink, EntityTextMention, EntityBlockquote, EntityExpandableBlockquote}, "description": "1 bold, 2 italic, 3 underline, 4 strikethrough, 5 spoiler, 6 code, 7 pre, 8 text_link, 9 text_mention, 10 blockquote, 11 expandable_blockquote. url is required only for text_link; language is optional only for pre; external_user_id is required only for text_mention."},
		"offset_utf16": map[string]any{"type": "integer", "minimum": 0},
		"length_utf16": map[string]any{"type": "integer", "minimum": 1},
		"url":          text, "language": text, "external_user_id": text,
	}, "type", "offset_utf16", "length_utf16")
	button := map[string]any{"oneOf": []any{object(map[string]any{"label": text, "url": text}, "label", "url"), object(map[string]any{"label": text}, "label")}}
	parts := []struct {
		format      StandardFormat
		description string
		fields      map[string]any
		required    []string
		example     string
	}{
		{StandardText, "Text with optional entities measured in UTF-16 code units; compose with other formats.", map[string]any{"text": text, "entities": map[string]any{"type": "array", "items": entity}}, []string{"text"}, `{"type":"text","text":"Details","entities":[{"type":1,"offset_utf16":0,"length_utf16":7}]}`},
		{StandardMarkdown, "CommonMark with strikethrough; compose with other formats.", map[string]any{"content": text}, []string{"content"}, `{"type":"markdown","content":"**Details**"}`},
		{StandardImage, "Image with an optional caption.", map[string]any{"source": source, "caption": text}, []string{"source"}, `{"type":"image","source":{"https_url":"https://example.com/image.jpg"},"caption":"Image"}`},
		{StandardVideo, "Video with an optional caption.", map[string]any{"source": source, "caption": text}, []string{"source"}, `{"type":"video","source":{"media_ref":"<uploaded-media-ref>"},"caption":"Video"}`},
		{StandardVoice, "Voice recording with an optional caption.", map[string]any{"source": source, "caption": text}, []string{"source"}, `{"type":"voice","source":{"media_ref":"<uploaded-media-ref>"},"caption":"Voice"}`},
		{StandardFile, "File with an optional display filename, MIME type and caption.", map[string]any{"source": source, "caption": text, "filename": text, "mime": text}, []string{"source"}, `{"type":"file","source":{"media_ref":"<uploaded-media-ref>"},"filename":"report.pdf","mime":"application/pdf"}`},
		{StandardMention, "Mention a platform user in the target session.", map[string]any{"user_id": text, "display": text}, []string{"user_id"}, `{"type":"mention","user_id":"12345","display":"Alex"}`},
		{StandardQuote, "Reply to a confirmed message reference from the same session and instance.", map[string]any{"message_ref": text}, []string{"message_ref"}, `{"type":"quote","message_ref":"<confirmed-message-ref>"}`},
		{StandardForward, "Forward bot-authored nodes or confirmed messages from the same session and instance; nodes may be mixed.", map[string]any{"nodes": array(map[string]any{"oneOf": []any{object(map[string]any{"parts": array(map[string]any{"$ref": "#/$defs/part"})}, "parts"), object(map[string]any{"message_ref": text}, "message_ref")}})}, []string{"nodes"}, `{"type":"forward","nodes":[{"parts":[{"type":"text","text":"Summary"}]},{"message_ref":"<confirmed-message-ref>"}]}`},
		{StandardButtons, "Rows of link buttons or visible choices; a choice submits its label as the clicking user's input.", map[string]any{"rows": array(array(button))}, []string{"rows"}, `{"type":"buttons","rows":[[{"label":"Continue"},{"label":"Documentation","url":"https://example.com/docs"}]]}`},
	}

	// 2. Build the shared set of part schemas for recursive forward nodes.
	var alternatives []any
	for _, part := range parts {
		part.fields[PartFieldType] = map[string]any{"const": part.format.Key().Name}
		alternatives = append(alternatives, object(part.fields, append([]string{PartFieldType}, part.required...)...))
	}
	// The target's declarations select valid extension names and versions. This schema describes the common envelope.
	alternatives = append(alternatives, object(map[string]any{
		PartFieldType:    map[string]any{"type": "string", "description": "A declared extension name from get_message_format"},
		PartFieldVersion: map[string]any{"type": "integer", "minimum": 1},
		PartFieldPayload: map[string]any{"type": "object"},
	}, PartFieldType, PartFieldVersion, PartFieldPayload))

	// 3. Encode each format's schema and a full send_message example.
	out := make([]MessageFormat, 0, len(parts))
	for i, part := range parts {
		schema := alternatives[i].(map[string]any)
		if part.format == StandardForward {
			// Keep the root separate from the recursive definition to avoid creating a Go map cycle.
			schema = object(part.fields, PartFieldType, "nodes")
			schema["$defs"] = map[string]any{"part": map[string]any{"oneOf": alternatives}}
		}

		example := `{"parts":[` + part.example + `]}`
		switch part.format {
		case StandardText, StandardMarkdown, StandardMention, StandardQuote:
			example = `{"parts":[` + part.example + `,{"type":"image","source":{"https_url":"https://example.com/image.jpg"}}]}`
		case StandardButtons:
			example = `{"parts":[{"type":"text","text":"Choose an option"},` + part.example + `]}`
		}

		// These schemas use fixed JSON values, so an encoding failure is an internal definition error.
		raw, err := json.Marshal(schema)
		if err != nil {
			panic(err)
		}
		key := part.format.Key()
		out = append(out, MessageFormat{Name: key.Name, Version: key.Version, Status: SupportUnknown, Description: part.description, SchemaJSON: raw, ExampleJSON: json.RawMessage(example)})
	}
	return out
}
