package adapter

import (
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

// Add 记录一次物理操作，覆盖 PartIndex 为从零开始的记录序号；其余字段原样保留。
func (r *Receipt) Add(part message.PartResult) {
	part.PartIndex = uint32(len(r.parts))
	r.parts = append(r.parts, part)
}

// MarkNotAttempted 按片段下标分组补齐前序失败后剩余的物理操作。
func (r *Receipt) MarkNotAttempted(segmentGroups ...[]uint32) {
	for _, indexes := range segmentGroups {
		r.Add(message.PartResult{SegmentIndexes: indexes, Status: message.PartNotAttempted})
	}
}

// Result 汇总接受状态、首个已接受消息 ID 与首个物理操作错误，同时保留全部回执。
func (r *Receipt) Result(providerAcceptedAt time.Time, capabilitiesUsed []message.Capability) (*message.SendResult, *errcode.Error) {
	// 1. 按执行顺序收集已接受消息与首个错误。
	result := &message.SendResult{
		Session: r.to, AdapterInstanceID: r.instanceID,
		ProviderAcceptedAt: providerAcceptedAt, CapabilitiesUsed: capabilitiesUsed,
		PartResults: append([]message.PartResult(nil), r.parts...),
	}
	accepted, unknown := 0, false
	var safe *errcode.Error
	for _, part := range r.parts {
		if safe == nil && part.Error != nil {
			safe = part.Error
		}
		switch part.Status {
		case message.PartAccepted:
			accepted++
			result.PlatformMessageIDs = append(result.PlatformMessageIDs, part.PlatformMessageIDs...)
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
