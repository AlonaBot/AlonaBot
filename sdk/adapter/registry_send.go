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
	rendered, safe := b.checkChain(raw, target, false, validate.AdapterChain)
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

// send dispatches a chain from Core after its resource preparation and preflight.
func (b *boundAdapter[I]) send(instance Instance, ctx context.Context, target *pb.Target, raw *pb.MessageChain) (*message.SendResult, *errcode.Error) {
	return b.sendChain(instance, ctx, target, raw, true)
}

// sendChain sends through a plan, a whole-chain sender or standalone methods,
// in that order. prepared means Core already handled resources such as media
// and buttons. If a platform operation fails, the receipt can still record
// earlier operations that succeeded.
func (b *boundAdapter[I]) sendChain(instance Instance, ctx context.Context, target *pb.Target, raw *pb.MessageChain, prepared bool) (*message.SendResult, *errcode.Error) {
	// 1. Validate every segment and build any typed standalone callbacks before contacting the platform.
	// An invalid last segment must not cause the valid prefix to be sent.
	validateChain := validate.Chain
	if prepared {
		validateChain = validate.AdapterChain
	}
	rendered, safe := b.checkChain(raw, target, prepared, validateChain)
	if safe != nil {
		return nil, safe
	}
	to := convert.SessionFromProto(target)
	chain := convert.ChainFromProto(rendered, target)
	operations, safe := b.prepareSegments(chain)
	if safe != nil {
		return nil, safe
	}

	// 2. Check the complete combination, except where Core already did so before preparing media leases or buttons.
	checkCombination := true
	if prepared {
		needsPreparation, err := b.definitions.NeedsPreparation(raw, target)
		if err != nil {
			return nil, registryValidationError(err)
		}
		checkCombination = !needsPreparation
	}
	if checkCombination {
		combination := chain
		if prepared && rendered != raw {
			combination = convert.ChainFromProto(raw, target)
		}
		status, safe := b.checkCombination(instance.(I), ctx, to, combination)
		if safe != nil {
			return nil, safe
		}
		if status == message.SupportUnsupported {
			return nil, errcode.Unsupported.New("adapter rejected message combination")
		}
	}

	// 3. Use exactly one path: plan, whole chain, then standalone callbacks by preference.
	// Do not try another path after failure; the first sender may have sent part of the chain.
	if b.planner {
		plan, safe := instance.(SendPlanner).SendPlan(ctx, to, chain)
		if safe != nil {
			return nil, safe
		}
		return ExecuteSendPlan(ctx, to, len(chain), plan)
	}

	if safe := sendContextError(ctx); safe != nil {
		// Standalone callbacks use the same receipt path even on cancellation,
		// so each input segment is still represented as not attempted.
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

// checkChain validates the chain against the registered formats and checks
// resources inside extension payloads. Resource checks use a copy and leave
// raw unchanged. The return value is raw or a chain with Markdown rendered.
//
// Set prepared when Core has already checked the original media sources.
// Pass a validateChain function that allows Core metadata only when the
// caller is entitled to use it.
func (b *boundAdapter[I]) checkChain(raw *pb.MessageChain, target *pb.Target, prepared bool, validateChain func(*pb.MessageChain) error) (*pb.MessageChain, *errcode.Error) {
	// 1. Validate the original chain, including resources embedded in extensions. Reject attachments with no
	// whole-chain sender first so the caller sees Unsupported rather than a resource error.
	if !b.chain {
		for _, segment := range raw.GetSegments() {
			if segment.GetReference() != nil || segment.GetButtons() != nil {
				return nil, errcode.Unsupported.New("attached formats require a chain sender")
			}
		}
	}
	if err := validateChain(raw); err != nil {
		return nil, registryValidationError(err)
	}
	if err := b.checkResourceStructure(raw, target, validateChain); err != nil {
		return nil, registryValidationError(err)
	}

	// 2. Apply the registered format and size rules to the original segments. Keep Core's decisions on prepared media.
	if err := b.definitions.CheckFormats(raw, target, b.formats, prepared); err != nil {
		return nil, registryValidationError(err)
	}

	// 3. Render Markdown only after its original format has passed validation. Recheck the result before giving it to a sender.
	rendered, err := markdown.RichChain(raw)
	if err != nil {
		return nil, errcode.Unsupported.New(err.Error())
	}
	if rendered != raw {
		if err := validateChain(rendered); err != nil {
			return nil, registryValidationError(err)
		}
	}
	return rendered, nil
}

// checkResourceStructure validates resources embedded in extensions without modifying chain.
func (b *boundAdapter[I]) checkResourceStructure(chain *pb.MessageChain, target *pb.Target, validateChain func(*pb.MessageChain) error) error {
	attached := func(segment *pb.Segment) error {
		return validateChain(&pb.MessageChain{Segments: []*pb.Segment{{Data: &pb.Segment_Text{Text: &pb.TextSegment{Text: "resource"}}}, segment}})
	}
	return b.definitions.WalkChain(proto.CloneOf(chain), target, validate.ResourceVisitor{
		Chain: func(chain *pb.MessageChain, _ *pb.Target) error { return validateChain(chain) },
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
// Call it after format validation. Whole-chain senders and planners receive
// standard segments directly rather than using the returned closures.
// Nested forwards are traversed for validation, not flattened into top-level
// send operations.
func (b *boundAdapter[I]) prepareSegments(chain message.Chain) ([]sendSegment[I], *errcode.Error) {
	operations := make([]sendSegment[I], 0, len(chain))
	for _, segment := range chain {
		// Check nested forwards without promoting their children to top-level sends.
		if forward, ok := segment.(message.ForwardSegment); ok {
			for _, item := range forward.Items {
				if _, safe := b.prepareSegments(item.Chain); safe != nil {
					return nil, safe
				}
			}
		}

		// Only the exact registered extension version supplies a payload validator and sender.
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
