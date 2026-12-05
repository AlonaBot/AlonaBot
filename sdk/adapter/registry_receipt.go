package adapter

import (
	"context"
	"slices"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

func sendSegments[I Instance](instance I, ctx context.Context, to, instanceID string, operations []sendSegment[I]) (*message.SendResult, *errcode.Error) {
	receipt := NewReceipt(to, instanceID)
	var acceptedAt time.Time
	var capabilities []message.Capability
	var firstError *errcode.Error
	for index, send := range operations {
		// 1. 记录当前片段返回的每个物理结果、实际能力与最新接受时间。
		result, safe := send(instance, ctx, to)
		parts := segmentParts(result)
		if result != nil {
			if result.ProviderAcceptedAt.After(acceptedAt) {
				acceptedAt = result.ProviderAcceptedAt
			}
			for _, capability := range result.CapabilitiesUsed {
				if !slices.ContainsFunc(capabilities, func(existing message.Capability) bool {
					return existing.Name == capability.Name && existing.Version == capability.Version
				}) {
					capabilities = append(capabilities, capability)
				}
			}
		}

		// 2. 平台已给出的部件错误保留原值；只有单独返回的错误才关联到失败部件。
		if safe != nil && !slices.ContainsFunc(parts, func(part message.PartResult) bool { return part.Error != nil }) {
			for i := range parts {
				if parts[i].Status == message.PartRejected || parts[i].Status == message.PartUnknown {
					parts[i].Error = safe
					break
				}
			}
		}
		if safe == nil {
			for _, part := range parts {
				if part.Error != nil {
					safe = part.Error
					break
				}
			}
		}
		accepted := result != nil && result.Status == message.SendAccepted
		for _, part := range parts {
			accepted = accepted && part.Status == message.PartAccepted
			part.SegmentIndexes = []uint32{uint32(index)}
			receipt.Add(part)
		}
		if safe == nil && accepted {
			continue
		}

		// 3. 补齐剩余片段，独立保留平台返回的原错误。
		firstError = safe
		for next := index + 1; next < len(operations); next++ {
			receipt.MarkNotAttempted([]uint32{uint32(next)})
		}
		break
	}
	result, safe := receipt.Result(acceptedAt, capabilities)
	if firstError != nil {
		safe = firstError
	}
	return result, safe
}

func segmentParts(result *message.SendResult) []message.PartResult {
	if result == nil {
		return []message.PartResult{{Status: message.PartRejected}}
	}
	if len(result.PartResults) > 0 {
		return slices.Clone(result.PartResults)
	}
	part := message.PartResult{Status: message.PartRejected, PlatformMessageIDs: result.PlatformMessageIDs}
	switch result.Status {
	case message.SendAccepted:
		part.Status = message.PartAccepted
		if len(part.PlatformMessageIDs) == 0 && result.PrimaryPlatformMessageID != "" {
			part.PlatformMessageIDs = []string{result.PrimaryPlatformMessageID}
		}
		part.MessageIDsUnavailable = len(part.PlatformMessageIDs) == 0
	case message.SendUnknown:
		part.Status = message.PartUnknown
	}
	return []message.PartResult{part}
}
