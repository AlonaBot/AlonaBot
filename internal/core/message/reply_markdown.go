package message

import (
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/markdown"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/proto"
)

func (d *replyDecoration) forgetMarkdown() {
	d.markdown = nil
	d.prefix = ""
}

func (d *replyDecoration) rebaseMarkdown(previous, current *pb.MessageChain) {
	if d.markdown == nil || proto.Equal(previous, current) {
		return
	}
	original := markdown.ReplySegment(previous, d.markdown.SegmentPath).GetMarkdown()
	if original == nil {
		d.forgetMarkdown()
		return
	}

	// Hook 的修改只在原片段仍唯一可识别时保留修饰，避免将前缀移给另一条同文片段。
	_, previousCount := findReplyMarkdown(previous, original, nil)
	path, currentCount := findReplyMarkdown(current, original, nil)
	if previousCount != 1 || currentCount != 1 {
		d.forgetMarkdown()
		return
	}
	d.markdown.SegmentPath = path
}

func findReplyMarkdown(chain *pb.MessageChain, want *pb.MarkdownSegment, parent []uint32) ([]uint32, int) {
	var path []uint32
	var count int
	for i, segment := range chain.GetSegments() {
		if md := segment.GetMarkdown(); md != nil && proto.Equal(md, want) {
			path = append(slices.Clone(parent), uint32(i))
			count++
		}
		for j, item := range segment.GetForward().GetItems() {
			child := append(slices.Clone(parent), uint32(i), uint32(j))
			found, matches := findReplyMarkdown(item.GetChain(), want, child)
			if matches > 0 {
				path = found
				count += matches
			}
		}
	}
	return path, count
}
