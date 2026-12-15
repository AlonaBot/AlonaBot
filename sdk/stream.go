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

// Stream sends text increments to the default chat, using edits when advertised by the event.
// It returns receipts in request order, including those obtained before a later error.
func (c *invocation) Stream(next func(context.Context) (string, error)) ([]*message.SendResult, error) {
	// 1. Resolve the trusted target and its text limits before reading from next.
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

	// 2. Without edit support, buffer until EOF and send the resulting text in bounded messages.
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

	// 3. With edit support, append increments, finish each full message and flush the final text at EOF.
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

// streamCapabilities reads send and edit support from the event.
// For an inherited chat, it looks up the text limit and uses buffered sending.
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

// streamOutput tracks the target, the current message and receipts from the whole stream.
type streamOutput struct {
	context   *invocation
	target    *pb.Target
	limit     *message.TextLimit
	text      strings.Builder
	units     uint64
	sent      bool
	displayed int    // UTF-8 byte length acknowledged by the last successful request for this message
	ref       string // editable reference from the first send receipt
	results   []*message.SendResult
}

// append fills messages up to the text limit, finishing each before starting the next.
func (s *streamOutput) append(delta string) error {
	if delta == "" {
		return nil
	}

	// 1. Fill the current message at rune boundaries using the adapter's text limit.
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

		// 2. Finish the full message before resetting its state and consuming the rest.
		if delta != "" {
			if err := s.flush(true); err != nil {
				return err
			}
			s.text.Reset()
			s.units, s.displayed, s.sent, s.ref = 0, 0, false, ""
		}
	}

	// 3. Send the first text of a new message or try an edit without waiting for the target's throttle.
	return s.flush(false)
}

// flush sends or edits the current message and appends any receipt. It advances displayed only on success.
func (s *streamOutput) flush(wait bool) error {
	if s.text.Len() == s.displayed {
		return nil
	}
	if err := s.context.ctx.Err(); err != nil {
		return err
	}

	// 1. Send the first text with reply settings, or edit the existing message under its throttle.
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
		session, sessionError := registry.WireSession(s.context.ctx)
		if sessionError != nil {
			return sessionError
		}
		throttle := sessionStreamThrottle(session, s.target)
		acquired, acquireError := throttle.acquire(s.context.ctx, session.Done(), wait)
		if acquireError != nil || !acquired {
			return acquireError
		}
		// Hold the token across the RPC to serialize edits for this target without holding the Session map lock.
		result, err = s.edit()
		throttle.release()
	}

	// 2. Keep any receipt and mark the text current only after a successful request.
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

// edit updates the sent message using the original chat target and the active parent call.
func (s *streamOutput) edit() (*message.SendResult, error) {
	c := s.context
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}

	_, id, err := convert.RefToProto(s.ref)
	if err != nil {
		return nil, err
	}

	// Use the reference for the message ID only, so editing and throttling use the same trusted target.
	target := s.target
	chain, err := convert.ContentToProto(message.Text(s.text.String()), target)
	if err != nil {
		return nil, err
	}

	return registry.CallMessage(c.ctx, wire.ServiceEdit, &pb.EditRequest{To: target, PlatformMessageId: id, Chain: chain}, c.inbound)
}

const streamEditInterval = time.Second // minimum pause between edits to the same target
