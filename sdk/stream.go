package sdk

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AlonaBot/AlonaBot/contracts/adapterops"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Stream 向可信默认会话发送文本增量，按已声明的实例能力编辑或分条发送。
// next 返回的文本先处理，io.EOF 正常结束；失败时按请求顺序保留全部已有回执。
func (c *invocation) Stream(next func(context.Context) (string, error)) ([]*message.SendResult, error) {
	// 1. 在读取输入前取得可信目标及其文本发送能力。
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}
	target := c.target()
	if target == nil {
		return nil, errcode.NoDefaultTarget.New("no default target")
	}
	if next == nil {
		return nil, errcode.InvalidArgument.New("stream callback is nil")
	}
	edit, limit, err := c.streamCapabilities()
	if err != nil {
		return nil, err
	}
	stream := streamOutput{context: c, target: target, limit: limit}

	// 2. 无编辑能力时正常结束后按上限发送缓存，输入错误时不发布缓存。
	if !edit {
		var text strings.Builder
		for {
			if err := c.ctx.Err(); err != nil {
				return nil, err
			}
			delta, err := next(c.Context())
			text.WriteString(delta)
			if canceled := c.ctx.Err(); canceled != nil {
				return nil, canceled
			}
			if errors.Is(err, io.EOF) {
				sendError := stream.append(text.String())
				return stream.results, sendError
			}
			if err != nil {
				return nil, err
			}
		}
	}

	// 3. 编辑流逐段填充当前消息，换条前刷新旧消息，结束后刷新余量。
	for {
		if err := c.ctx.Err(); err != nil {
			return stream.results, err
		}
		delta, err := next(c.Context())
		if canceled := c.ctx.Err(); canceled != nil {
			return stream.results, canceled
		}
		if outputError := stream.append(delta); outputError != nil {
			return stream.results, outputError
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return stream.results, err
			}
			flushError := stream.flush(true)
			return stream.results, flushError
		}
	}
}

// streamCapabilities 使用事件提供的发送和编辑能力；继承目标时查询出站文本上限。
// 出站描述未提供编辑能力时采用缓冲发送。
func (c *invocation) streamCapabilities() (edit bool, limit *message.TextLimit, err error) {
	if c.event != nil {
		for _, capability := range c.Event().Capabilities {
			if !capability.Supported {
				continue
			}
			switch capability.Name {
			case adapterops.EditCapability:
				edit = true
			case adapterops.SendCapability:
				limit = capability.TextLimit
			}
		}
		return edit, limit, nil
	}

	description, err := registry.CallDescribeMessage(c.ctx, nil, c.inbound)
	if err != nil {
		return false, nil, err
	}
	for _, format := range description.Formats {
		if format.Name == string(message.StandardText) {
			return false, format.TextLimit, nil
		}
	}
	return false, nil, nil
}

// streamOutput 保存默认目标、当前消息的增量以及本次流已取得的回执。
type streamOutput struct {
	context   *invocation
	target    *pb.Target
	limit     *message.TextLimit
	text      strings.Builder
	units     uint64
	sent      bool
	displayed int    // 当前消息最后一次成功请求的 UTF-8 字节长度。
	ref       string // 只取首次 Send 的真实回执。
	results   []*message.SendResult
}

// append 按文本限额写入增量，换条时刷新并重置当前消息的状态，保留已有回执。
func (s *streamOutput) append(delta string) error {
	if delta == "" {
		return nil
	}
	for delta != "" {
		end := len(delta)
		if s.limit != nil {
			end = 0
			for offset, r := range delta {
				_, width := utf8.DecodeRuneInString(delta[offset:])
				units := uint64(1)
				switch s.limit.Unit {
				case message.TextUTF16CodeUnits:
					if r > 0xffff {
						units = 2
					}
				case message.TextBytes:
					units = uint64(width)
				}
				if units > s.limit.Max {
					s.text.WriteString(delta[:end])
					if err := s.flush(true); err != nil {
						return err
					}
					return errcode.InvalidArgument.New("a code point exceeds the text limit")
				}
				if units > s.limit.Max-s.units {
					break
				}
				s.units += units
				end = offset + width
			}
		}
		s.text.WriteString(delta[:end])
		delta = delta[end:]
		if delta != "" {
			if err := s.flush(true); err != nil {
				return err
			}
			s.text.Reset()
			s.units, s.displayed, s.sent, s.ref = 0, 0, false, ""
		}
	}
	return s.flush(false)
}

// flush 发送或更新当前消息并追加回执，失败时保留实际回执及上次成功显示的位置。
func (s *streamOutput) flush(wait bool) error {
	if s.text.Len() == s.displayed {
		return nil
	}
	if err := s.context.ctx.Err(); err != nil {
		return err
	}
	var result *message.SendResult
	var err error
	if !s.sent {
		result, err = s.context.send(message.Text(s.text.String()), registry.SendOptions{ReplyConfig: true})
		s.sent = true
		if result != nil {
			s.ref = result.Ref()
		}
	} else {
		if s.ref == "" {
			return errcode.FailedPrecondition.New("stream message has no editable ID")
		}
		session, sessionError := currentSession(s.context.ctx)
		if sessionError != nil {
			return sessionError
		}
		throttle := sessionStreamThrottle(session, s.target)
		acquired, acquireError := throttle.acquire(s.context.ctx, session.Done(), wait)
		if acquireError != nil || !acquired {
			return acquireError
		}
		// 令牌跨 RPC 保持同目标的编辑顺序，状态 mutex 不跨网络调用。
		result, err = s.edit()
		throttle.release()
	}
	if result != nil {
		s.results = append(s.results, result)
	}
	if canceled := s.context.ctx.Err(); canceled != nil {
		return canceled
	}
	if err == nil {
		s.displayed = s.text.Len()
	}
	return err
}

// edit 沿可信父调用更新已发送的流式消息，保留流开始时的目标账号。
func (s *streamOutput) edit() (*message.SendResult, error) {
	c := s.context
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}

	_, id, err := convert.RefToProto(s.ref)
	if err != nil {
		return nil, err
	}

	// 句柄只提供实际消息 ID，节流和编辑使用同一完整目标。
	target := s.target
	chain, err := convert.ContentToProto(message.Text(s.text.String()), target)
	if err != nil {
		return nil, err
	}

	return registry.CallMessage(c.ctx, wire.ServiceEdit, &pb.EditRequest{To: target, PlatformMessageId: id, Chain: chain}, c.inbound)
}

const streamEditInterval = time.Second // 同目标最小编辑间隔。
