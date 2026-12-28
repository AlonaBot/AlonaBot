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
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/internal/session"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Stream sends text increments to the default chat, using edits when advertised by the event.
// It returns one [message.StreamMessage] per platform message in send order, including entries
// produced before a later error.
func (c *invocation) Stream(next func(context.Context) (string, error)) ([]message.StreamMessage, error) {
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

	// 2. Buffer non-editable replies until EOF. Keep returned text even if next cancels the call.
	var buffered strings.Builder
	for {
		var delta string
		var inputError error
		stop := c.ctx.Err()
		if stop == nil {
			delta, inputError = next(c.ctx)
			stop = c.ctx.Err()
			if stop != nil && inputError != nil && inputError != stop && !errors.Is(inputError, io.EOF) {
				stop = errors.Join(stop, inputError)
			}
		}
		if !edit {
			buffered.WriteString(delta)
			if stop == nil && inputError == nil {
				continue
			}
			delta = buffered.String()
			if stop == nil && !errors.Is(inputError, io.EOF) {
				stop = inputError
			}
		}

		// 3. Split interrupted input as usual, without sending buffered or canceled text.
		if outputError := stream.append(delta, stop); outputError != nil {
			return stream.entries(), outputError
		}
		if inputError != nil {
			if errors.Is(inputError, io.EOF) {
				inputError = stream.flush(true)
			}
			return stream.entries(), inputError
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

// streamOutput accumulates receipts and confirmed text independently for each platform message.
type streamOutput struct {
	context   *invocation
	target    *pb.Target
	limit     *message.TextLimit
	text      strings.Builder
	units     uint64
	attempted int // Byte length last submitted, even if the platform did not confirm it.
	current   message.StreamMessage
	messages  []message.StreamMessage
}

// entries includes pending text even when cancellation prevents the final edit.
func (s *streamOutput) entries() []message.StreamMessage {
	if s.text.Len() == 0 {
		return s.messages
	}
	s.current.Text = s.text.String()
	return append(s.messages, s.current)
}

// append fills messages up to the text limit, finishing each before starting the next.
func (s *streamOutput) append(delta string, stop error) error {
	if delta == "" {
		return stop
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
					limitError := errcode.InvalidArgument.New("a code point exceeds the text limit")
					if stop != nil {
						return errors.Join(stop, limitError)
					}
					if err := s.flush(true); err != nil {
						return err
					}
					return limitError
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

		// 2. Finish the full message before recording its entry and consuming the rest.
		if delta != "" {
			if stop == nil {
				stop = s.flush(true)
				if stop != nil && s.context.ctx.Err() == nil {
					return stop
				}
			}
			s.messages = s.entries()
			s.text.Reset()
			s.units, s.attempted = 0, 0
			s.current = message.StreamMessage{}
		}
	}

	// 3. Send the first text of a new message or try an edit without waiting for the target's throttle.
	if stop != nil {
		return stop
	}
	return s.flush(false)
}

// flush sends or edits the current message and appends any receipt.
// Only SendAccepted advances the confirmed prefix; SendUnknown keeps the previous prefix and marks the last request unknown.
func (s *streamOutput) flush(wait bool) error {
	if s.text.Len() == s.attempted {
		return nil
	}
	if err := s.context.ctx.Err(); err != nil {
		return err
	}

	// 1. Send the first text with the platform forwarding threshold, or edit the existing message under its throttle.
	var result *message.SendResult
	var err error
	if s.attempted == 0 {
		result, err = s.context.send(message.Text(s.text.String()), registry.SendOptions{ForwardConfig: true})
		if result != nil && result.Status == message.SendAccepted {
			s.current.Ref = result.Ref()
		}
	} else {
		if s.current.Ref == "" {
			return errcode.FailedPrecondition.New("stream message has no editable ID")
		}
		sess, sessionError := registry.WireSession(s.context.ctx)
		if sessionError != nil {
			return sessionError
		}
		throttle := session.StreamThrottleFor(sess, s.target)
		acquired, acquireError := throttle.Acquire(s.context.ctx, sess.Done(), wait, streamEditInterval)
		if acquireError != nil || !acquired {
			return acquireError
		}
		// Hold the token across the RPC to serialize edits for this target without holding the Session map lock.
		result, err = s.edit()
		throttle.Release()
	}
	s.attempted = s.text.Len()

	// 2. Keep any receipt, update the confirmed prefix before reporting cancellation and return the request error.
	s.current.Unknown = result != nil && result.Status == message.SendUnknown
	if result != nil {
		s.current.Results = append(s.current.Results, result)
		if result.Status == message.SendAccepted {
			s.current.Accepted = s.text.String()
		}
	}
	if canceled := s.context.ctx.Err(); canceled != nil {
		if err != nil {
			return errors.Join(canceled, err)
		}
		return canceled
	}
	return err
}

// edit updates the sent message using the original chat target and the active parent call.
func (s *streamOutput) edit() (*message.SendResult, error) {
	c := s.context
	if !c.active.Load() {
		return nil, errcode.FailedPrecondition.New("handler context has expired")
	}

	_, id, err := convert.RefToProto(s.current.Ref)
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
