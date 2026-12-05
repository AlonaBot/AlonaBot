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

// ReplySegment 返回渲染指令在消息链中绑定的片段。
func ReplySegment(chain *pb.MessageChain, path []uint32) *pb.Segment {
	for i := 0; i < len(path); i += 2 {
		segments := chain.GetSegments()
		if uint64(path[i]) >= uint64(len(segments)) {
			return nil
		}
		segment := segments[path[i]]
		if i == len(path)-1 {
			return segment
		}
		items := segment.GetForward().GetItems()
		if uint64(path[i+1]) >= uint64(len(items)) {
			return nil
		}
		chain = items[path[i+1]].GetChain()
	}
	return nil
}
