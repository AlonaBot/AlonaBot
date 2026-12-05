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
