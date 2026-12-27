package markdown

import (
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/proto"
)

// RichChain 将通用 Markdown 渲染为富文本，保留片段顺序和转发节点。入参保持原状。
func RichChain(chain *pb.MessageChain) (*pb.MessageChain, error) {
	rendered := chain
	for index, segment := range chain.GetSegments() {
		if md := segment.GetMarkdown(); md != nil {
			text, err := RichText(md.GetContent())
			if err != nil {
				return nil, fmt.Errorf("segment[%d]: %w", index, err)
			}
			text.CoreMarkdown = true
			if rendered == chain {
				rendered = proto.CloneOf(chain)
			}
			rendered.Segments[index].Data = &pb.Segment_Text{Text: text}
		}
		for node, item := range segment.GetForward().GetItems() {
			rich, err := RichChain(item.GetChain())
			if err != nil {
				return nil, fmt.Errorf("segment[%d].forward.items[%d]: %w", index, node, err)
			}
			if rich != item.GetChain() {
				if rendered == chain {
					rendered = proto.CloneOf(chain)
				}
				rendered.Segments[index].GetForward().Items[node].Chain = rich
			}
		}
	}
	return rendered, nil
}

// PlainChain 将通用 Markdown 降级为普通文本，保留片段顺序和转发节点。入参保持原状。
func PlainChain(chain *pb.MessageChain) *pb.MessageChain {
	rendered := chain
	for index, segment := range chain.GetSegments() {
		if md := segment.GetMarkdown(); md != nil {
			if rendered == chain {
				rendered = proto.CloneOf(chain)
			}
			rendered.Segments[index].Data = &pb.Segment_Text{Text: &pb.TextSegment{Text: PlainText(md.GetContent())}}
		}
		for node, item := range segment.GetForward().GetItems() {
			plain := PlainChain(item.GetChain())
			if plain != item.GetChain() {
				if rendered == chain {
					rendered = proto.CloneOf(chain)
				}
				rendered.Segments[index].GetForward().Items[node].Chain = plain
			}
		}
	}
	return rendered
}
