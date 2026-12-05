package adapter

import (
	"slices"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Receipt 按执行顺序保存一次逻辑发送的完整物理回执。
type Receipt struct {
	to, instanceID string
	parts          []message.PartResult
}

// NewReceipt 创建指定会话与账号实例的回执。
func NewReceipt(to string, instanceID string) *Receipt {
	return &Receipt{to: to, instanceID: instanceID}
}

// Add 记录物理操作快照，覆盖 PartIndex 为从零开始的记录序号，并复制两个切片。
// 调用方可复用 SegmentIndexes 和 PlatformMessageIDs 的输入缓冲；Error 对象和其余字段原样保留。
func (r *Receipt) Add(part message.PartResult) {
	part.PartIndex = uint32(len(r.parts))
	part.SegmentIndexes = slices.Clone(part.SegmentIndexes)
	part.PlatformMessageIDs = slices.Clone(part.PlatformMessageIDs)
	r.parts = append(r.parts, part)
}

// MarkNotAttempted 按片段下标分组补齐前序失败后剩余的物理操作。
func (r *Receipt) MarkNotAttempted(segmentGroups ...[]uint32) {
	for _, indexes := range segmentGroups {
		r.Add(message.PartResult{SegmentIndexes: indexes, Status: message.PartNotAttempted})
	}
}

// Result 汇总接受状态、按首现去重的已接受消息 ID 与首个物理操作错误，同时保留全部物理回执。
func (r *Receipt) Result(providerAcceptedAt time.Time, capabilitiesUsed []message.Capability) (*message.SendResult, *errcode.Error) {
	// 1. 按执行顺序收集已接受消息与首个错误。
	result := &message.SendResult{
		Session: r.to, AdapterInstanceID: r.instanceID,
		ProviderAcceptedAt: providerAcceptedAt, CapabilitiesUsed: capabilitiesUsed,
		PartResults: append([]message.PartResult(nil), r.parts...),
	}
	accepted, unknown := 0, false
	seen := make(map[string]bool)
	var safe *errcode.Error
	for _, part := range r.parts {
		if safe == nil && part.Error != nil {
			safe = part.Error
		}
		switch part.Status {
		case message.PartAccepted:
			accepted++
			for _, id := range part.PlatformMessageIDs {
				if !seen[id] {
					result.PlatformMessageIDs = append(result.PlatformMessageIDs, id)
					seen[id] = true
				}
			}
		case message.PartUnknown:
			unknown = true
		}
	}

	if len(result.PlatformMessageIDs) > 0 {
		result.PrimaryPlatformMessageID = result.PlatformMessageIDs[0]
	}

	// 2. 以已接受操作优先，未接受时区分未知和明确拒绝。
	switch {
	case accepted > 0 && accepted == len(r.parts):
		result.Status = message.SendAccepted
	case accepted > 0:
		result.Status = message.SendPartial
	case unknown:
		result.Status = message.SendUnknown
	default:
		result.Status = message.SendRejected
	}

	return result, safe
}
