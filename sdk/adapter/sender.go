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

// ChainSender 接管整链发送，保留平台的完整物理回执与安全错误。
// PartResults 的 SegmentIndexes 按接收链的零基顶层下标填写；一次操作消费整链时关联全部下标。
// Core 依据主消息 ID 对应的已接受部件及片段下标保存回复编辑修饰。
// 原片段回执选项只映射已提供的下标；缺少或遗漏明细时，相应关联保持缺失。
type ChainSender interface {
	// SendChain 返回各计划物理操作的状态、片段下标及消息 ID，失败时仍保留已完成结果。
	SendChain(context.Context, string, message.Chain) (*message.SendResult, *errcode.Error)
}
