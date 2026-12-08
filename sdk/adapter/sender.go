package adapter

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// TextSender sends a standalone text segment.
type TextSender interface {
	SendText(context.Context, string, message.TextSegment) (*message.SendResult, *errcode.Error)
}

// MentionSender sends a standalone mention.
type MentionSender interface {
	SendMention(context.Context, string, message.MentionSegment) (*message.SendResult, *errcode.Error)
}

// ImageSender sends a standalone image.
type ImageSender interface {
	SendImage(context.Context, string, message.ImageSegment) (*message.SendResult, *errcode.Error)
}

// VideoSender sends a standalone video.
type VideoSender interface {
	SendVideo(context.Context, string, message.VideoSegment) (*message.SendResult, *errcode.Error)
}

// VoiceSender sends a standalone voice recording.
type VoiceSender interface {
	SendVoice(context.Context, string, message.VoiceSegment) (*message.SendResult, *errcode.Error)
}

// FileSender sends a standalone file.
type FileSender interface {
	SendFile(context.Context, string, message.FileSegment) (*message.SendResult, *errcode.Error)
}

// ForwardSender sends a standalone forward.
type ForwardSender interface {
	SendForward(context.Context, string, message.ForwardSegment) (*message.SendResult, *errcode.Error)
}

// ChainSender sends a complete chain and returns the platform operation receipts, including partial success.
// Set each part's SegmentIndexes to zero-based top-level positions in the supplied chain. Include every index when one operation consumes the whole chain.
// Core uses the accepted part associated with the primary message ID to preserve reply decorations on edit.
// When a caller requests original segment indexes, Core can map only the indexes supplied in the receipt.
type ChainSender interface {
	// SendChain returns the status, segment indexes and message IDs for each planned platform operation. Keep completed results when a later operation fails.
	SendChain(context.Context, string, message.Chain) (*message.SendResult, *errcode.Error)
}
