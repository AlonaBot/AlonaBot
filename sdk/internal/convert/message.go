// Package convert maps SDK messages, events, identities, receipts and adapter declarations to and from the wire protocol.
//
// The public SDK uses message and errcode types. These converters preserve optional fields and the error details needed by callers.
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

// optional returns a pointer to a nonzero value, or nil for an omitted protobuf field.
func optional[T comparable](value T) *T {
	var zero T
	if value == zero {
		return nil
	}
	return &value
}

// timestamp converts Unix milliseconds to time. A zero input represents a missing timestamp.
func timestamp(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// milliseconds returns Unix milliseconds, or zero for a missing timestamp.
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

// ErrorFromProto copies a safe error code and message. A nil error stays nil.
func ErrorFromProto(e *pb.ErrorInfo) *errcode.Error {
	if e == nil {
		return nil
	}
	return &errcode.Error{Code: errcode.Code(e.Code), Message: e.SafeMessage}
}

// ErrorToProto copies a public SDK error into the protocol envelope. A nil error stays nil.
func ErrorToProto(e *errcode.Error) *pb.ErrorInfo {
	if e == nil {
		return nil
	}
	return &pb.ErrorInfo{Code: pb.ErrorCode(e.Code), SafeMessage: e.Message}
}

// CapabilitiesFromProto copies capability declarations and their optional text limits.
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

// CapabilitiesToProto encodes capability declarations and their optional text limits.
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

// ContentChain wraps a single segment as a chain. Nil content yields a nil chain.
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

// ContentToProto encodes content for a Core send, validating its public sources and standard forwards.
func ContentToProto(m message.Content, target *pb.Target) (*pb.MessageChain, error) {
	c := ContentChain(m)
	if safe := checkPublicSources(c); safe != nil {
		return nil, safe
	}
	out, err := encodeOutboundChain(c, target)
	if err != nil {
		return nil, err
	}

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
	return out, nil
}

// EncodeOutboundContent encodes a nonempty outbound chain. The caller validates its resources before dispatch.
func EncodeOutboundContent(m message.Content, target *pb.Target) (*pb.MessageChain, error) {
	return encodeOutboundChain(ContentChain(m), target)
}

// encodeOutboundChain rejects empty content and encodes it without inbound snapshots.
func encodeOutboundChain(chain message.Chain, target *pb.Target) (*pb.MessageChain, error) {
	if len(chain) == 0 {
		return nil, errcode.InvalidArgument.New("message chain must not be empty")
	}
	return chainToProto(chain, target, true)
}

// ChainToProto encodes every segment, preserving the distinction between an absent chain and an empty one.
func ChainToProto(c message.Chain, target *pb.Target) (*pb.MessageChain, error) {
	return chainToProto(c, target, false)
}

// chainEncodingError carries a public error and the underlying local cause.
type chainEncodingError struct {
	public *errcode.Error
	cause  error
}

// Error returns the public SDK error text.
func (e chainEncodingError) Error() string { return e.public.Error() }

// Unwrap exposes the public error and the original cause in that order.
func (e chainEncodingError) Unwrap() []error {
	return []error{e.public, e.cause}
}

// chainToProto encodes a chain and preserves absent chains. Outbound encoding omits inbound snapshots.
// A failed segment yields no chain and keeps the underlying encoding error.
func chainToProto(c message.Chain, target *pb.Target, outbound bool) (*pb.MessageChain, error) {
	out, err := native.EncodeChain(c, target, outbound)
	if err != nil {
		return nil, chainEncodingError{public: errcode.InvalidArgument.New(err.Error()), cause: err}
	}
	return out, nil
}

// checkPublicSources rejects platform file handles in standard media, including inside forwards. Core validates extension payloads separately.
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

// ImageFromProto converts the image bound to a command argument.
func ImageFromProto(p *pb.ImageSegment) *message.ImageSegment { return native.DecodeImage(p) }

// ChainFromProto decodes the chain using t to resolve message references.
func ChainFromProto(c *pb.MessageChain, t *pb.Target) message.Chain { return native.DecodeChain(c, t) }

// MediaRefFromProto decodes the upload receipt and copies its scope. A nil receipt stays nil.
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

// MediaRefToProto encodes a media reference and its scope. Core binds the account and platform for each target.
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
