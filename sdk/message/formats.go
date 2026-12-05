package message

import (
	"encoding/json"

	contractmessage "github.com/AlonaBot/AlonaBot/contracts/message"
)

// SupportStatus 表达本次查询或预检的支持状态。
type SupportStatus string

const (
	// SupportUnknown 表示缺少声明或决定组合的元数据。
	SupportUnknown SupportStatus = "unknown"
	// SupportSupported 表示已声明支持或本次可确定检查通过。
	SupportSupported SupportStatus = "supported"
	// SupportUnsupported 表示明确声明或预检拒绝。
	SupportUnsupported SupportStatus = "unsupported"
)

// MediaSourceName 指定格式支持的媒体来源。
type MediaSourceName = contractmessage.MediaSourceName

const (
	// SourceHTTPSURL 读取 HTTPS 地址。
	SourceHTTPSURL MediaSourceName = contractmessage.SourceHTTPSURL
	// SourceMediaRef 读取受管媒体。
	SourceMediaRef MediaSourceName = contractmessage.SourceMediaRef
	// SourceIncoming 读取入站媒体。
	SourceIncoming MediaSourceName = contractmessage.SourceIncoming
	// SourceInlineBase64 读取内联媒体。
	SourceInlineBase64 MediaSourceName = contractmessage.SourceInlineBase64
	// SourcePlatformFile 读取平台文件。
	SourcePlatformFile MediaSourceName = contractmessage.SourcePlatformFile
)

// MessageFormat 描述标准片段或指定版本的扩展载荷。
type MessageFormat struct {
	Name             string            `json:"name"`    // 标准格式名或 Adapter 声明的完整扩展名。
	Version          uint32            `json:"version"` // 标准格式为 1；扩展使用声明的载荷版本。
	Status           SupportStatus     `json:"status"`  // 描述当前目标的声明；最终发送仍会校验实际消息。
	Description      string            `json:"description"`
	SchemaJSON       json.RawMessage   `json:"schema_json,omitempty"`        // 标准格式描述 part，扩展描述该版本的 payload。
	ExampleJSON      json.RawMessage   `json:"example_json,omitempty"`       // 标准格式给完整 send_message 参数，扩展给 payload。
	Sources          []MediaSourceName `json:"sources,omitempty"`            // SDK 来源名；incoming 在消息工具中写作 attachment，缺省表示未知。
	TextLimit        *TextLimit        `json:"text_limit,omitempty"`         // nil 表示未声明文本限额，计量方式由 Unit 指定。
	ButtonLabelLimit *TextLimit        `json:"button_label_limit,omitempty"` // nil 表示未声明按钮标签限额，与回调令牌长度无关。
	AdapterID        string            `json:"adapter_id,omitempty"`         // 扩展所属 Adapter；标准格式可省略。
}

// CombinationRule 描述平台编排规则；ExampleJSON 包含完整 send_message 参数。
type CombinationRule struct {
	Name        string          `json:"name"`    // 预检错误可引用的稳定规则名。
	Formats     []string        `json:"formats"` // 涉及的标准格式名或完整扩展名。
	Description string          `json:"description"`
	ExampleJSON json.RawMessage `json:"example_json,omitempty"`
}

// OutboundDescription 汇集当前目标实例的标准格式、扩展和组合声明。
type OutboundDescription struct {
	Formats      []MessageFormat   `json:"formats"` // SDK 补齐全部标准格式，未声明项的支持状态为 unknown。
	Extensions   []MessageFormat   `json:"extensions"`
	Combinations []CombinationRule `json:"combinations"` // 编排说明；具体检查由 Adapter 实现。
}

// StandardFormats 返回各标准 part 的字段 Schema 和完整 send_message 例子。
// 状态初始为 unknown；来源与限制由目标实例的声明提供。
// Schema 使用消息工具的字段名，来源的 incoming 在工具中写作 attachment。
func StandardFormats() []MessageFormat {
	// 1. 建立标准字段、来源、实体与按钮的公共形状。
	text := map[string]any{"type": "string"}
	object := func(properties map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	}
	array := func(items any) map[string]any { return map[string]any{"type": "array", "items": items, "minItems": 1} }
	var sources []any
	for _, name := range []string{string(SourceHTTPSURL), string(SourceMediaRef), "attachment", "local_path"} {
		sources = append(sources, object(map[string]any{name: text}, name))
	}
	source := map[string]any{"oneOf": sources}
	entity := object(map[string]any{
		"type":         map[string]any{"type": "integer", "enum": []EntityType{EntityBold, EntityItalic, EntityUnderline, EntityStrikethrough, EntitySpoiler, EntityCode, EntityPre, EntityTextLink, EntityTextMention}, "description": "1 bold, 2 italic, 3 underline, 4 strikethrough, 5 spoiler, 6 code, 7 pre, 8 text_link, 9 text_mention. url is required only for text_link; language is optional only for pre; external_user_id is required only for text_mention."},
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

	// 2. 递归节点引用同一组片段 Schema，扩展保持通用载荷形状。
	var alternatives []any
	for _, part := range parts {
		part.fields["type"] = map[string]any{"const": part.format.Key().Name}
		alternatives = append(alternatives, object(part.fields, append([]string{"type"}, part.required...)...))
	}
	// 扩展名称与版本由本轮目标声明校验，递归节点仅描述公共载荷形状。
	alternatives = append(alternatives, object(map[string]any{
		"type":    map[string]any{"type": "string", "description": "A declared extension name from get_message_format"},
		"version": map[string]any{"type": "integer", "minimum": 1},
		"payload": map[string]any{"type": "object"},
	}, "type", "version", "payload"))

	// 3. 为每个格式编码字段 Schema 和完整发送例子。
	out := make([]MessageFormat, 0, len(parts))
	for i, part := range parts {
		schema := alternatives[i].(map[string]any)
		if part.format == StandardForward {
			// 根与递归定义分开，避免在序列化时形成 Go map 环。
			schema = object(part.fields, "type", "nodes")
			schema["$defs"] = map[string]any{"part": map[string]any{"oneOf": alternatives}}
		}

		example := `{"parts":[` + part.example + `]}`
		switch part.format {
		case StandardText, StandardMarkdown, StandardMention, StandardQuote:
			example = `{"parts":[` + part.example + `,{"type":"image","source":{"https_url":"https://example.com/image.jpg"}}]}`
		case StandardButtons:
			example = `{"parts":[{"type":"text","text":"Choose an option"},` + part.example + `]}`
		}

		// Schema 仅由固定 JSON 值构造，编码失败表示内部定义错误。
		raw, err := json.Marshal(schema)
		if err != nil {
			panic(err)
		}
		key := part.format.Key()
		out = append(out, MessageFormat{Name: key.Name, Version: key.Version, Status: SupportUnknown, Description: part.description, SchemaJSON: raw, ExampleJSON: json.RawMessage(example)})
	}
	return out
}
