package validate

import (
	"fmt"
	"slices"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	contractmessage "github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// FormatCapability 返回标准格式对应的实例能力名。
func FormatCapability(name string) string {
	switch name {
	case "text":
		return adapterops.SendCapability
	case "quote":
		return "message.reference"
	default:
		return "message." + name
	}
}

// DeclaredFormats 检查标准格式的支持状态、媒体来源与单段文本及按钮标签限额。
func DeclaredFormats(description *pb.MessageDescription, chain *pb.MessageChain) *Error {
	return declaredFormats(description, chain, false)
}

// AdapterFormats 校验已准备的出站链；原来源策略已在 Core 租约前校验。
func AdapterFormats(description *pb.MessageDescription, chain *pb.MessageChain) *Error {
	return declaredFormats(description, chain, true)
}

// declaredFormats 递归检查声明的格式、来源与文本限额；prepared 时受管来源沿用 Core 已完成的准入。
func declaredFormats(description *pb.MessageDescription, chain *pb.MessageChain, prepared bool) *Error {
	for _, segment := range chain.GetSegments() {
		// 1. 从当前片段提取格式名、媒体来源和适用文字。
		name := ""
		text := ""
		var source *pb.MediaSource
		switch s := segment.GetData().(type) {
		case *pb.Segment_Text:
			name = "text"
			text = s.Text.GetText()
			if s.Text.GetCoreMarkdown() {
				name = "markdown"
			}
		case *pb.Segment_Markdown:
			name = "markdown"
			text = s.Markdown.GetContent()
		case *pb.Segment_Mention:
			name = "mention"
		case *pb.Segment_Image:
			name = "image"
			source = s.Image.GetSource()
			text = s.Image.GetCaption()
		case *pb.Segment_Video:
			name = "video"
			source = s.Video.GetSource()
			text = s.Video.GetCaption()
		case *pb.Segment_Voice:
			name = "voice"
			source = s.Voice.GetSource()
			text = s.Voice.GetCaption()
		case *pb.Segment_File:
			name = "file"
			source = s.File.GetSource()
			text = s.File.GetCaption()
		case *pb.Segment_Reference:
			name = "quote"
		case *pb.Segment_Forward:
			name = "forward"
		case *pb.Segment_Buttons:
			name = "buttons"
		}

		// 2. 按 Adapter 声明核对当前片段的格式和内容限制。
		for _, format := range description.GetFormats() {
			if format.Name != name {
				continue
			}
			if format.Status == pb.SupportStatus_SUPPORT_STATUS_UNSUPPORTED {
				return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: fmt.Sprintf("adapter instance declares message format %q unsupported", name)}
			}
			if safe := formatSource(format, source, prepared); safe != nil {
				return safe
			}
			if exceedsTextLimit(text, format.TextLimit) {
				return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: fmt.Sprintf("message format %q exceeds text limit", name)}
			}
			for _, row := range segment.GetButtons().GetRows() {
				for _, button := range row.GetButtons() {
					if exceedsTextLimit(button.GetLabel(), format.ButtonLabelLimit) {
						return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: "button label exceeds text limit"}
					}
				}
			}
		}

		// 3. 当前片段通过后递归核对转发中的消息链。
		for _, item := range segment.GetForward().GetItems() {
			if safe := declaredFormats(description, item.GetChain(), prepared); safe != nil {
				return safe
			}
		}
	}
	return nil
}

// formatSource 检查调用时的来源类型；受管来源在 Core 准备后沿用原准入结果。
func formatSource(format *pb.MessageFormat, source *pb.MediaSource, prepared bool) *Error {
	if source != nil && len(format.Sources) > 0 && (!prepared || !isManagedSource(source)) {
		name := sourceName(source)
		if !slices.Contains(format.Sources, name) {
			return &Error{Code: pb.ErrorCode_ERROR_CODE_UNSUPPORTED, Message: fmt.Sprintf("message format %q does not support source %q", format.Name, name)}
		}
	}
	return nil
}

// sourceName 返回协议媒体来源对应的契约名称，未选择来源时返回空值。
func sourceName(source *pb.MediaSource) string {
	switch source.GetSource().(type) {
	case *pb.MediaSource_HttpsUrl:
		return string(contractmessage.SourceHTTPSURL)
	case *pb.MediaSource_MediaRef:
		return string(contractmessage.SourceMediaRef)
	case *pb.MediaSource_IncomingRef:
		return string(contractmessage.SourceIncoming)
	case *pb.MediaSource_InlineBase64:
		return string(contractmessage.SourceInlineBase64)
	case *pb.MediaSource_PlatformFile:
		return string(contractmessage.SourcePlatformFile)
	}
	return ""
}

// NeedsSendPreparation 报告消息在发送前是否需要 Core 签发按钮或解析受管媒体。
func NeedsSendPreparation(chain *pb.MessageChain) bool {
	for _, segment := range chain.GetSegments() {
		if segment.GetButtons() != nil ||
			isManagedSource(segment.GetImage().GetSource()) || isManagedSource(segment.GetVideo().GetSource()) ||
			isManagedSource(segment.GetVoice().GetSource()) || isManagedSource(segment.GetFile().GetSource()) {
			return true
		}
		for _, item := range segment.GetForward().GetItems() {
			if NeedsSendPreparation(item.GetChain()) {
				return true
			}
		}
	}
	return false
}

// isManagedSource 识别须经 Core 授权或解析的媒体来源。
func isManagedSource(source *pb.MediaSource) bool {
	switch source.GetSource().(type) {
	case *pb.MediaSource_MediaRef, *pb.MediaSource_IncomingRef, *pb.MediaSource_PlatformFile:
		return true
	default:
		return false
	}
}

// exceedsTextLimit 按声明的字节、码点或 UTF-16 单位比较文本长度；省略限额时返回 false。
func exceedsTextLimit(text string, limit *pb.TextLimit) bool {
	if limit == nil {
		return false
	}
	var length uint64
	switch limit.Unit {
	case pb.TextUnit_TEXT_UNIT_BYTES:
		length = uint64(len(text))
	case pb.TextUnit_TEXT_UNIT_UNICODE_CODE_POINTS:
		length = uint64(utf8.RuneCountInString(text))
	case pb.TextUnit_TEXT_UNIT_UTF16_CODE_UNITS:
		for _, r := range text {
			length += uint64(utf16.RuneLen(r))
		}
	}
	return length > limit.Max
}
