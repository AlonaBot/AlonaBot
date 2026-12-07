// Package convert 在 SDK 的协议边界转换消息、事件、身份、回执与 Adapter 声明。
//
// 公共 SDK 使用 message 与 errcode 类型；本包保留 protobuf 编解码及可选字段语义。
package convert

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	native "github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// optional 为非零值分配协议可选字段，零值返回 nil。
func optional[T comparable](value T) *T {
	var zero T
	if value == zero {
		return nil
	}
	return &value
}

// timestamp 将非零 Unix 毫秒转成时间，零值表示未提供时间。
func timestamp(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// milliseconds 将已知时间转成 Unix 毫秒，零时间返回 0。
func milliseconds(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// SessionFromProto returns the instance-qualified session for a chat target.
func SessionFromProto(t *pb.Target) string { return native.SessionFromProto(t) }

// TargetToProto parses the session's instance and chat; Core binds its platform and account.
func TargetToProto(s string) (*pb.Target, error) {
	instance, _, chatID, threadID, err := message.ParseSID(s)
	if err != nil {
		return nil, err
	}
	_, rest, _ := strings.Cut(s, ":")
	typeName, _, _ := strings.Cut(rest, ":")
	return &pb.Target{AdapterInstanceId: instance, ChatId: typeName + ":" + chatID, ThreadId: optional(threadID)}, nil
}

// RefToProto parses a message reference into its target and platform message ID.
func RefToProto(ref string) (*pb.Target, string, error) {
	target, id, err := native.RefToProto(ref)
	if err != nil {
		return nil, "", errcode.InvalidArgument.New(err.Error())
	}
	return target, id, nil
}

// ErrorFromProto 保留安全错误的数值和文案。
func ErrorFromProto(e *pb.ErrorInfo) *errcode.Error {
	if e == nil {
		return nil
	}
	return &errcode.Error{Code: errcode.Code(e.Code), Message: e.SafeMessage}
}

// ErrorToProto 转换 SDK 安全错误。
func ErrorToProto(e *errcode.Error) *pb.ErrorInfo {
	if e == nil {
		return nil
	}
	return &pb.ErrorInfo{Code: pb.ErrorCode(e.Code), SafeMessage: e.Message}
}

// CapabilitiesFromProto 转换平台能力集合。
func CapabilitiesFromProto(in []*pb.Capability) []message.Capability {
	var out []message.Capability
	for _, c := range in {
		capability := message.Capability{Name: c.Name, Version: c.Version, Supported: c.Supported}
		if c.TextLimit != nil {
			capability.TextLimit = &message.TextLimit{Max: c.TextLimit.Max, Unit: message.TextUnit(c.TextLimit.Unit)}
		}
		out = append(out, capability)
	}
	return out
}

// CapabilitiesToProto 转换 SDK 的平台能力集合。
func CapabilitiesToProto(in []message.Capability) []*pb.Capability {
	var out []*pb.Capability
	for _, c := range in {
		capability := &pb.Capability{Name: c.Name, Version: c.Version, Supported: c.Supported}
		if c.TextLimit != nil {
			capability.TextLimit = &pb.TextLimit{Max: c.TextLimit.Max, Unit: pb.TextUnit(c.TextLimit.Unit)}
		}
		out = append(out, capability)
	}
	return out
}

// ContentChain 将单片段归一为链；nil 表示没有内容。
func ContentChain(m message.Content) message.Chain {
	switch c := m.(type) {
	case message.Chain:
		return c
	case message.Segment:
		return message.Chain{c}
	default:
		return nil
	}
}

// ContentToProto 在显式发送边界拒绝空内容。
func ContentToProto(m message.Content, target *pb.Target) (*pb.MessageChain, error) {
	c := ContentChain(m)
	if len(c) == 0 {
		return nil, errcode.InvalidArgument.New("message chain must not be empty")
	}
	return chainToProto(c, target, true)
}

// ChainToProto 保留空链与 absent 的区别，递归转换全部片段。
func ChainToProto(c message.Chain, target *pb.Target) (*pb.MessageChain, error) {
	return chainToProto(c, target, false)
}

// chainEncodingError 保留 SDK 错误的显示文本及产生它的本地错误。
type chainEncodingError struct {
	public *errcode.Error
	cause  error
}

// Error 返回 SDK 错误的既有文案。
func (e chainEncodingError) Error() string { return e.public.Error() }

// Unwrap 先交付 SDK 错误，再交付原始原因。
func (e chainEncodingError) Unwrap() []error {
	return []error{e.public, e.cause}
}

// chainToProto 保留 absent 链并映射共享编码错误，出站时先拒绝 Core 专属来源，再检查标准转发。
// 任一片段失败时不交付部分协议链，转换后的 SDK 错误与本地原因均可沿错误链读取。
func chainToProto(c message.Chain, target *pb.Target, outbound bool) (*pb.MessageChain, error) {
	// 1. 公共发送边界在 Session/RPC 前拒绝标准链内的已准备平台文件。
	if outbound {
		if safe := checkPublicSources(c); safe != nil {
			return nil, safe
		}
	}

	// 2. 由共享模型编码片段，保留 SDK 既有的具体错误类型与文案。
	out, err := native.EncodeChain(c, target, outbound)
	if err != nil {
		return nil, chainEncodingError{public: errcode.InvalidArgument.New(err.Error()), cause: err}
	}

	// 3. 出站标准转发继续校验递归结构；扩展 JSON 沿声明契约交给 Core。
	if outbound {
		for _, segment := range out.GetSegments() {
			if segment.GetForward() != nil {
				if err := validate.Chain(&pb.MessageChain{Segments: []*pb.Segment{segment}}); err != nil {
					var validation *validate.Error
					if errors.As(err, &validation) {
						return nil, chainEncodingError{public: errcode.Code(validation.Code).New(validation.Message), cause: err}
					}
					return nil, err
				}
			}
		}
	}
	return out, nil
}

// checkPublicSources 只检查标准媒体及递归转发，扩展载荷保持其原生 JSON 合同。
func checkPublicSources(chain message.Chain) *errcode.Error {
	for _, segment := range chain {
		var source message.MediaSource
		switch value := segment.(type) {
		case message.ImageSegment:
			source = value.Source
		case message.VideoSegment:
			source = value.Source
		case message.VoiceSegment:
			source = value.Source
		case message.FileSegment:
			source = value.Source
		case message.ForwardSegment:
			for _, node := range value.Items {
				if safe := checkPublicSources(node.Chain); safe != nil {
					return safe
				}
			}
		}
		if source.PlatformFile != "" {
			return errcode.InvalidArgument.New("platform_file is reserved for Core")
		}
	}
	return nil
}

// ImageFromProto 转换命令图片参数。
func ImageFromProto(p *pb.ImageSegment) *message.ImageSegment { return native.DecodeImage(p) }

// ChainFromProto 将协议消息转换为原生消息。
func ChainFromProto(c *pb.MessageChain, t *pb.Target) message.Chain { return native.DecodeChain(c, t) }

// MediaRefFromProto 转换上传回执与范围。
func MediaRefFromProto(m *pb.MediaRef) *message.MediaRef {
	if m == nil {
		return nil
	}
	out := &message.MediaRef{Token: m.Token, Size: m.Size, MIME: m.Mime, SHA256: slices.Clone(m.Sha256), ExpiresAt: timestamp(m.ExpiresAtUnixMs), ConsumerPluginIDs: slices.Clone(m.GetScope().GetConsumerPluginIds())}
	for _, t := range m.GetScope().GetTargets() {
		out.Sessions = append(out.Sessions, SessionFromProto(t))
	}
	return out
}

// MediaRefToProto 转换媒体范围，目标账号与实例由 Core 负责补齐。
func MediaRefToProto(m *message.MediaRef) (*pb.MediaRef, error) {
	if m == nil {
		return nil, nil
	}
	out := &pb.MediaRef{Token: m.Token, Size: m.Size, Mime: m.MIME, Sha256: slices.Clone(m.SHA256), ExpiresAtUnixMs: milliseconds(m.ExpiresAt)}
	if len(m.ConsumerPluginIDs) > 0 || len(m.Sessions) > 0 {
		out.Scope = &pb.MediaScope{ConsumerPluginIds: slices.Clone(m.ConsumerPluginIDs)}
	}
	for _, s := range m.Sessions {
		t, err := TargetToProto(s)
		if err != nil {
			return nil, fmt.Errorf("media scope: %w", err)
		}
		out.Scope.Targets = append(out.Scope.Targets, t)
	}
	return out, nil
}
