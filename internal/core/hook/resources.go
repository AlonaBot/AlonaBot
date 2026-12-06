package hook

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/adapter"
	"google.golang.org/protobuf/proto"
)

// incomingSnapshots 将本次 Prepare 产生的令牌与原位置的完整来源快照配对。
// prepared 须保持 original 的资源数量及遍历顺序；遍历可能规范化扩展 JSON，失败时不返回部分映射。
func incomingSnapshots(original, prepared *pb.Event, definitions *adapter.Definitions) (map[string]*pb.IncomingMedia, error) {
	// 1. 复制各个原始位置的元数据，相同对象在不同位置的描述分别保留。
	var sources []*pb.IncomingMedia
	if err := definitions.WalkEvent(original, adapter.ResourceVisitor{Media: func(source *pb.MediaSource) error {
		if incoming := source.GetIncomingRef(); incoming != nil {
			sources = append(sources, proto.CloneOf(incoming))
		}
		return nil
	}}); err != nil {
		return nil, err
	}

	// 2. 只登记交付给当前 Hook 的令牌，后续回包可按身份删除、复制或重排。
	index := 0
	snapshots := make(map[string]*pb.IncomingMedia)
	err := definitions.WalkEvent(prepared, adapter.ResourceVisitor{Media: func(source *pb.MediaSource) error {
		if incoming := source.GetIncomingRef(); incoming != nil {
			snapshots[incoming.Token] = sources[index]
			index++
		}
		return nil
	}})
	if err != nil {
		return nil, err
	}
	return snapshots, nil
}
