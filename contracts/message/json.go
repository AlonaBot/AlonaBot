package message

import (
	"encoding/json"
	"fmt"
)

type jsonSegment struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

// MarshalJSON 以显式片段判别字段编码原生消息链。
func (c Chain) MarshalJSON() ([]byte, error) {
	if c == nil {
		return []byte("null"), nil
	}

	segments := make([]jsonSegment, 0, len(c))
	for _, segment := range c {
		if err := Error(segment); err != nil {
			return nil, err
		}

		name := ""
		switch segment.(type) {
		case TextSegment:
			name = "text"
		case MarkdownSegment:
			name = "markdown"
		case MentionSegment:
			name = "mention"
		case ImageSegment:
			name = "image"
		case VideoSegment:
			name = "video"
		case VoiceSegment:
			name = "voice"
		case FileSegment:
			name = "file"
		case ReferenceSegment:
			name = "quote"
		case ForwardSegment:
			name = "forward"
		case ButtonsSegment:
			name = "buttons"
		case ExtensionSegment:
			name = "extension"
		default:
			return nil, fmt.Errorf("missing native message segment")
		}

		raw, err := json.Marshal(segment)
		if err != nil {
			return nil, err
		}
		segments = append(segments, jsonSegment{Type: name, Value: raw})
	}
	return json.Marshal(segments)
}

// UnmarshalJSON 按判别字段恢复具体片段，保留嵌套链与扩展原文。
func (c *Chain) UnmarshalJSON(raw []byte) error {
	// 1. 读取片段判别字段，null 保持为 nil 链。
	var segments []jsonSegment
	if err := json.Unmarshal(raw, &segments); err != nil {
		return err
	}
	if segments == nil {
		*c = nil
		return nil
	}

	// 2. 按判别字段解码并恢复具体值类型，错误保留原链和失败位置。
	result := make(Chain, 0, len(segments))
	for index, entry := range segments {
		var segment Segment
		switch entry.Type {
		case "text":
			segment = &TextSegment{}
		case "markdown":
			segment = &MarkdownSegment{}
		case "mention":
			segment = &MentionSegment{}
		case "image":
			segment = &ImageSegment{}
		case "video":
			segment = &VideoSegment{}
		case "voice":
			segment = &VoiceSegment{}
		case "file":
			segment = &FileSegment{}
		case "quote":
			segment = &ReferenceSegment{}
		case "forward":
			segment = &ForwardSegment{}
		case "buttons":
			segment = &ButtonsSegment{}
		case "extension":
			segment = &ExtensionSegment{}
		default:
			return fmt.Errorf("segment[%d]: unknown native message type %q", index, entry.Type)
		}
		if err := json.Unmarshal(entry.Value, segment); err != nil {
			return fmt.Errorf("segment[%d]: %w", index, err)
		}
		switch s := segment.(type) {
		case *TextSegment:
			segment = *s
		case *MarkdownSegment:
			segment = *s
		case *MentionSegment:
			segment = *s
		case *ImageSegment:
			segment = *s
		case *VideoSegment:
			segment = *s
		case *VoiceSegment:
			segment = *s
		case *FileSegment:
			segment = *s
		case *ReferenceSegment:
			segment = *s
		case *ForwardSegment:
			segment = *s
		case *ButtonsSegment:
			segment = *s
		case *ExtensionSegment:
			segment = *s
		}
		result = append(result, segment)
	}

	// 3. 全部片段成功后替换结果，避免交付部分解码的链。
	*c = result
	return nil
}
