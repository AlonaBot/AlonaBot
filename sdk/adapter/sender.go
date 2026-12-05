package adapter

import (
	"context"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// TextSender 提供平台的文本发送能力。
type TextSender interface {
	SendText(context.Context, string, message.TextSegment) (*message.SendResult, *errcode.Error)
}

// MentionSender 提供平台的独立提及发送能力。
type MentionSender interface {
	SendMention(context.Context, string, message.MentionSegment) (*message.SendResult, *errcode.Error)
}

// ImageSender 提供平台的图片发送能力。
type ImageSender interface {
	SendImage(context.Context, string, message.ImageSegment) (*message.SendResult, *errcode.Error)
}

// VideoSender 提供平台的视频发送能力。
type VideoSender interface {
	SendVideo(context.Context, string, message.VideoSegment) (*message.SendResult, *errcode.Error)
}

// VoiceSender 提供平台的语音发送能力。
type VoiceSender interface {
	SendVoice(context.Context, string, message.VoiceSegment) (*message.SendResult, *errcode.Error)
}

// FileSender 提供平台的文件发送能力。
type FileSender interface {
	SendFile(context.Context, string, message.FileSegment) (*message.SendResult, *errcode.Error)
}

// ForwardSender 提供平台的转发发送能力。
type ForwardSender interface {
	SendForward(context.Context, string, message.ForwardSegment) (*message.SendResult, *errcode.Error)
}

// ChainSender 提供平台的Chain发送能力。
type ChainSender interface {
	SendChain(context.Context, string, message.Chain) (*message.SendResult, *errcode.Error)
}
