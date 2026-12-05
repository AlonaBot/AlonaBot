package validate

import (
	"unicode/utf16"
	"unicode/utf8"

	"github.com/AlonaBot/AlonaBot/contracts/markdown"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// MarkdownReply 渲染 Core 指定的回复片段，按 Markdown 策略检查合并后的实际文本。
func MarkdownReply(description *pb.MessageDescription, chain *pb.MessageChain, reply *pb.AdapterMarkdownReply) (*pb.TextSegment, *Error) {
	md := markdown.ReplySegment(chain, reply.GetSegmentPath()).GetMarkdown()
	prefix := reply.GetPrefix()
	if md == nil || prefix == "" || !utf8.ValidString(prefix) {
		return nil, &Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "invalid Markdown reply rendering instruction"}
	}
	text, err := markdown.RichText(md.GetContent())
	if err != nil {
		return nil, &Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: err.Error()}
	}
	text.CoreMarkdown = true
	text.Text = prefix + text.Text
	offset := uint32(len(utf16.Encode([]rune(prefix))))
	for _, entity := range text.Entities {
		entity.OffsetUtf16 += offset
	}
	formatText := &pb.Segment{Data: &pb.Segment_Markdown{Markdown: &pb.MarkdownSegment{Content: text.Text}}}
	if safe := DeclaredFormats(description, &pb.MessageChain{Segments: []*pb.Segment{formatText}}); safe != nil {
		return nil, safe
	}
	return text, nil
}
