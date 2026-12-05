package adapter

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// sendSegments 依次执行独立片段，保留每次回执；错误、取消或未完全接受后，其余片段标为未尝试。
func sendSegments[I Instance](instance I, ctx context.Context, to, instanceID string, operations []sendSegment[I]) (*message.SendResult, *errcode.Error) {
	receipt := NewReceipt(to, instanceID)
	var acceptedAt time.Time
	var capabilities []message.Capability
	var firstError *errcode.Error
	var confirmedPartialIDs []string
	primary := ""
	for index, send := range operations {
		// 1. 每次物理发送前检查取消；已执行片段保留实际能力与最新接受时间。
		if safe := sendContextError(ctx); safe != nil {
			firstError = safe
			for next := index; next < len(operations); next++ {
				receipt.MarkNotAttempted([]uint32{uint32(next)})
			}
			break
		}

		result, safe := send(instance, ctx, to)
		parts := segmentParts(result)
		if result != nil {
			// Sender 的顶层 partial ID 明确确认了投递；unknown 物理部件本身没有这项保证。
			if result.Status == message.SendPartial && len(result.PartResults) == 0 {
				confirmedPartialIDs = slices.Clone(result.PlatformMessageIDs)
				if len(confirmedPartialIDs) == 0 && result.PrimaryPlatformMessageID != "" {
					confirmedPartialIDs = []string{result.PrimaryPlatformMessageID}
				}
			}
			if primary == "" && (result.Status == message.SendAccepted || result.Status == message.SendPartial) {
				primary = result.PrimaryPlatformMessageID
				if primary == "" && len(result.PlatformMessageIDs) > 0 {
					primary = result.PlatformMessageIDs[0]
				}
			}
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

	// 汇总物理记录后保留 Sender 给出的首个主 ID 与原始错误。
	result, safe := receipt.Result(acceptedAt, capabilities)
	for _, id := range confirmedPartialIDs {
		if !slices.Contains(result.PlatformMessageIDs, id) {
			result.PlatformMessageIDs = append(result.PlatformMessageIDs, id)
		}
	}
	if len(confirmedPartialIDs) > 0 {
		result.Status = message.SendPartial
	}
	if primary != "" {
		result.PrimaryPlatformMessageID = primary
	}
	if firstError != nil {
		safe = firstError
	}
	return result, safe
}

// segmentParts 保留平台物理明细；缺少明细的部分成功以未知部件保留已确认 ID。
func segmentParts(result *message.SendResult) []message.PartResult {
	if result == nil {
		return []message.PartResult{{Status: message.PartRejected}}
	}
	if len(result.PartResults) > 0 {
		return slices.Clone(result.PartResults)
	}
	part := message.PartResult{Status: message.PartRejected, PlatformMessageIDs: result.PlatformMessageIDs}
	if len(part.PlatformMessageIDs) == 0 && result.PrimaryPlatformMessageID != "" {
		part.PlatformMessageIDs = []string{result.PrimaryPlatformMessageID}
	}
	switch result.Status {
	case message.SendAccepted:
		part.Status = message.PartAccepted
		part.MessageIDsUnavailable = len(part.PlatformMessageIDs) == 0
	case message.SendUnknown, message.SendPartial:
		part.Status = message.PartUnknown
	}
	return []message.PartResult{part}
}

// sendContextError 将实际取消或到期转换为既有 SDK 错误码，未结束时返回 nil。
func sendContextError(ctx context.Context) *errcode.Error {
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return errcode.DeadlineExceeded.New(err.Error())
		}
		return errcode.Cancelled.New(err.Error())
	}
	return nil
}
