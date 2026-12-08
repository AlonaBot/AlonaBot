package adapter

import (
	"context"
	"errors"

	"github.com/AlonaBot/AlonaBot/contracts/markdown"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

// checkMessage checks formats and extensions and runs the read-only combination callback on the original chain. Core has already checked target access.
func (b *boundAdapter[I]) checkMessage(instance Instance, ctx context.Context, target *pb.Target, raw *pb.MessageChain) (message.SupportStatus, *errcode.Error) {
	rendered, safe := b.checkChain(raw, target, false)
	if safe != nil {
		return message.SupportUnsupported, safe
	}
	if _, safe := b.prepareSegments(convert.ChainFromProto(rendered, target)); safe != nil {
		return message.SupportUnsupported, safe
	}
	return b.checkCombination(instance.(I), ctx, convert.SessionFromProto(target), convert.ChainFromProto(raw, target))
}

// checkCombination calls the frozen check callback, returns unknown when none is registered and rejects invalid statuses.
func (b *boundAdapter[I]) checkCombination(instance I, ctx context.Context, to string, chain message.Chain) (message.SupportStatus, *errcode.Error) {
	if b.check == nil {
		return message.SupportUnknown, nil
	}

	status, safe := b.check(instance, ctx, to, chain)
	switch status {
	case message.SupportSupported, message.SupportUnknown, message.SupportUnsupported:
		return status, safe
	default:
		return message.SupportUnknown, errcode.InvalidArgument.New("invalid adapter check status")
	}
}

// send checks a chain before dispatching it as a whole or in standalone segments. It returns available platform receipts with any error.
func (b *boundAdapter[I]) send(instance Instance, ctx context.Context, target *pb.Target, raw *pb.MessageChain) (*message.SendResult, *errcode.Error) {
	// 1. Validate the chain and prepare typed extensions before sending anything.
	rendered, safe := b.checkChain(raw, target, true)
	if safe != nil {
		return nil, safe
	}
	to := convert.SessionFromProto(target)
	chain := convert.ChainFromProto(rendered, target)
	operations, safe := b.prepareSegments(chain)
	if safe != nil {
		return nil, safe
	}

	// 2. Check combinations here only when Core did not need to preflight the original chain before issuing media leases or button tokens.
	needsPreparation, err := b.definitions.NeedsPreparation(raw, target)
	if err != nil {
		return nil, registryValidationError(err)
	}
	if !needsPreparation {
		original := chain
		if rendered != raw {
			original = convert.ChainFromProto(raw, target)
		}
		status, safe := b.checkCombination(instance.(I), ctx, to, original)
		if safe != nil {
			return nil, safe
		}
		if status == message.SupportUnsupported {
			return nil, errcode.Unsupported.New("adapter rejected message combination")
		}
	}

	// 3. Prefer the whole-chain sender. Standalone dispatch records each attempted or skipped segment.
	if safe := sendContextError(ctx); safe != nil {
		if !b.chain {
			return sendSegments(instance.(I), ctx, to, operations)
		}
		return nil, safe
	}
	if b.chain {
		return instance.(ChainSender).SendChain(ctx, to, chain)
	}
	return sendSegments(instance.(I), ctx, to, operations)
}

// checkChain checks the chain against frozen formats and validates extension resource structure. It returns the original chain or the Markdown-rendered result.
// Resource validation walks a clone and leaves raw unchanged.
// prepared tells the format checker that Core already checked the original media sources.
func (b *boundAdapter[I]) checkChain(raw *pb.MessageChain, target *pb.Target, prepared bool) (*pb.MessageChain, *errcode.Error) {
	// 1. Reject attached formats without a whole-chain sender before generic chain and resource validation, so the caller receives Unsupported.
	if !b.chain {
		for _, segment := range raw.GetSegments() {
			if segment.GetReference() != nil || segment.GetButtons() != nil {
				return nil, errcode.Unsupported.New("attached formats require a chain sender")
			}
		}
	}
	if err := validate.AdapterChain(raw); err != nil {
		return nil, registryValidationError(err)
	}
	if err := b.checkResourceStructure(raw, target); err != nil {
		return nil, registryValidationError(err)
	}

	// 2. Check format support and limits. For prepared media, keep Core's decision on the original source.
	if err := b.definitions.CheckFormats(raw, target, b.formats, prepared); err != nil {
		return nil, registryValidationError(err)
	}

	// 3. Render Markdown after checking its declared format. Standalone dispatch uses the registered TextSender for the rendered segment.
	rendered, err := markdown.RichChain(raw)
	if err != nil {
		return nil, errcode.Unsupported.New(err.Error())
	}
	if rendered != raw {
		if err := validate.AdapterChain(rendered); err != nil {
			failure := err.(*validate.Error)
			return nil, errcode.Code(failure.Code).New(failure.Message)
		}
	}
	return rendered, nil
}

// checkResourceStructure validates resources embedded in extensions without modifying chain.
func (b *boundAdapter[I]) checkResourceStructure(chain *pb.MessageChain, target *pb.Target) error {
	attached := func(segment *pb.Segment) error {
		return validate.AdapterChain(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "resource"}}}, segment}})
	}
	return b.definitions.WalkChain(proto.CloneOf(chain), target, validate.ResourceVisitor{
		Chain: func(chain *pb.MessageChain, _ *pb.Target) error { return validate.AdapterChain(chain) },
		Media: func(source *pb.MediaSource) error {
			return attached(&pb.Segment{Data: &pb.Segment_Image{Image: &pb.ImageSegment{Source: source}}})
		},
		Reference: func(reference *pb.ReferenceSegment, _ *pb.Target) error {
			// A native reference omits the account. Core already authorized the target, so fill it only on the copy used for structure validation.
			if reference.Target != nil && reference.Target.AccountId == "" {
				reference.Target.AccountId = target.GetAccountId()
			}
			return attached(&pb.Segment{Data: &pb.Segment_Reference{Reference: reference}})
		},
		Buttons: func(buttons *pb.ButtonsSegment) error {
			return attached(&pb.Segment{Data: &pb.Segment_Buttons{Buttons: buttons}})
		},
	})
}

// prepareSegments validates extension payloads, including nested forwards, and returns the top-level operations ready to send.
// Call it after format validation. With a ChainSender, standard segments are left to SendChain.
func (b *boundAdapter[I]) prepareSegments(chain message.Chain) ([]sendSegment[I], *errcode.Error) {
	operations := make([]sendSegment[I], 0, len(chain))
	for _, segment := range chain {
		if forward, ok := segment.(message.ForwardSegment); ok {
			for _, item := range forward.Items {
				if _, safe := b.prepareSegments(item.Chain); safe != nil {
					return nil, safe
				}
			}
		}

		if extension, ok := segment.(message.ExtensionSegment); ok {
			key := message.FormatKey{Name: extension.Name, Version: extension.Version}
			binding, declared := b.extensions[key]
			if !declared || extension.AdapterID != b.AdapterID() {
				return nil, errcode.Unsupported.Errorf("message format %q version %d is not declared", key.Name, key.Version)
			}
			if err := validate.ExtensionPayload(binding.schema, extension.PayloadJSON); err != nil {
				return nil, errcode.InvalidArgument.Errorf("validate extension %q: %v", extension.Name, err)
			}
			if binding.prepare != nil {
				send, safe := binding.prepare(segment)
				if safe != nil {
					return nil, safe
				}
				operations = append(operations, send)
			}
		} else if !b.chain {
			operations = append(operations, b.standards[segmentKey(segment)](segment))
		}
	}
	return operations, nil
}

// segmentKey identifies the standard format of a standalone segment or returns the zero key for other segments.
func segmentKey(segment message.Segment) message.FormatKey {
	switch segment.(type) {
	case message.TextSegment:
		return message.StandardText.Key()
	case message.MentionSegment:
		return message.StandardMention.Key()
	case message.ImageSegment:
		return message.StandardImage.Key()
	case message.VideoSegment:
		return message.StandardVideo.Key()
	case message.VoiceSegment:
		return message.StandardVoice.Key()
	case message.FileSegment:
		return message.StandardFile.Key()
	case message.ForwardSegment:
		return message.StandardForward.Key()
	default:
		return message.FormatKey{}
	}
}

// registryValidationError preserves shared validation codes and maps other resource errors to [errcode.InvalidArgument].
func registryValidationError(err error) *errcode.Error {
	var validation *validate.Error
	if errors.As(err, &validation) {
		return errcode.Code(validation.Code).New(validation.Message)
	}
	return errcode.InvalidArgument.New(err.Error())
}
