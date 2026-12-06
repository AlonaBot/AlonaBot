package message

import (
	"fmt"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"google.golang.org/protobuf/proto"
)

// replySources 按发送链顶层片段的位置记录原链的零基索引。
// nil 表示跳过映射；空来源表示 Core 插入的片段，forward 封装记录其中全部原片段。
type replySources [][]uint32

// newReplySources 为消息链的每个片段记录其原始输入下标。
func newReplySources(chain *pb.MessageChain) replySources {
	sources := make(replySources, len(chain.Segments))
	for i := range sources {
		sources[i] = []uint32{uint32(i)}
	}
	return sources
}

// insert 在指定位置插入无原始输入的回复修饰，返回更新后的映射。
func (s replySources) insert(index int) replySources {
	return slices.Insert(s, index, []uint32(nil))
}

// forward 将所有输入下标归到唯一的转发片段。
func (s replySources) forward() replySources {
	var original []uint32
	for _, indexes := range s {
		original = append(original, indexes...)
	}
	return replySources{original}
}

// result 只改返回调用方的副本；观察、Hook 与回复修饰记账继续使用平台原回执。
func (s replySources) result(result *pb.SendResult) (*pb.SendResult, error) {
	if s == nil || result == nil {
		return result, nil
	}

	// 1. 校验 Adapter 回执下标；越界时返回完整原回执及错误。
	for _, part := range result.PartResults {
		for _, index := range part.SegmentIndexes {
			if uint64(index) >= uint64(len(s)) {
				return result, fmt.Errorf("map reply receipt: adapter segment index %d exceeds sent chain length %d", index, len(s))
			}
		}
	}

	// 2. 在副本中映射并去重，Core 插入片段的空来源不占原链下标。
	mapped := proto.CloneOf(result)
	for _, part := range mapped.PartResults {
		var original []uint32
		for _, index := range part.SegmentIndexes {
			for _, source := range s[index] {
				if !slices.Contains(original, source) {
					original = append(original, source)
				}
			}
		}
		part.SegmentIndexes = original
	}
	return mapped, nil
}
