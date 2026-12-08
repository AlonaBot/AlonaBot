package sdk

import (
	"errors"
	"fmt"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
	"google.golang.org/protobuf/proto"
)

// GetSegments returns copies of matching segments from the current message in their original order.
//
// Select only images from the incoming chain.
//
//	images, err := c.GetSegments[message.ImageSegment]()
//	if err != nil {
//		return err
//	}
//	c.Logger().Debug("received images", "count", len(images))
//
// Read quoted content when the reference has an available snapshot.
//
//	quotes, err := c.GetSegments[message.ReferenceSegment]()
//	if err != nil {
//		return err
//	}
//	for _, quote := range quotes {
//		if quote.Snapshot != nil {
//			c.Logger().Debug("quoted segments", "count", len(quote.Snapshot.Chain))
//		}
//	}
//
// Use message.Segment to select all segments. Forward and reference content is read only
// when selected and absent from the event. A failed read returns the segment with any
// content the platform did provide and an error identifying its position. An empty
// selection returns an empty slice.
//
// See [Receive images].
//
// [Receive images]: https://alonabot.github.io/en/docs/advanced/media#receive-images
func (c incomingMessage) GetSegments[T message.Segment]() ([]T, error) {
	segments := make([]T, 0)
	inv := c.source
	if !inv.active.Load() {
		return segments, errcode.FailedPrecondition.New("handler context has expired")
	}

	// 1. Copy the event chain so returned media tokens and nested segments belong to the caller.
	payload := inv.event.GetEventPayload()
	current := payload.GetMessageCreated().GetChain()
	if edited := payload.GetMessageEdited(); edited != nil {
		current = edited.GetChain()
	}
	chain := proto.CloneOf(current)
	target := inv.target()

	// 2. Read only selected resource types, retaining their positions if the platform rejects a read.
	var failures []error
	for index, segment := range convert.ChainFromProto(chain, target) {
		if _, matches := segment.(T); !matches {
			continue
		}
		var err error
		switch selected := segment.(type) {
		case message.ForwardSegment:
			segment, err = inv.readForward(selected)
		case message.ReferenceSegment:
			segment, err = inv.readReference(selected, chain.Segments[index].GetReference())
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("segment[%d]: %w", index, err))
		}
		segments = append(segments, segment.(T))
	}
	return segments, errors.Join(failures...)
}

// readForward resolves missing nodes in place and preserves inline nodes and their order.
func (c *invocation) readForward(segment message.ForwardSegment) (message.ForwardSegment, error) {
	// The resource lookup can resolve nodes that are unavailable as individual messages.
	unexpanded := segment.PlatformForwardID != "" && !slices.ContainsFunc(segment.Items, func(item message.ForwardItem) bool {
		return item.Chain != nil
	})
	if len(segment.Items) == 0 || unexpanded {
		items, err := registry.CallReadNodes(c.ctx, nil, c.target(), segment, c.inbound)
		if err == nil || len(items) > 0 {
			segment.Items = items
		}
		return segment, err
	}

	// The node response can omit failures and has no input indexes.
	var failures []error
	for index, item := range segment.Items {
		if item.PlatformMessageID == "" {
			continue
		}
		resolved, err := c.readMessageNode(item.PlatformMessageID)
		if err != nil {
			failures = append(failures, fmt.Errorf("items[%d]: %w", index, err))
		}
		if resolved != nil {
			segment.Items[index] = *resolved
		}
	}
	return segment, errors.Join(failures...)
}

// readReference verifies the target and reads only the directly referenced message.
func (c *invocation) readReference(segment message.ReferenceSegment, original *pb.ReferenceSegment) (message.ReferenceSegment, error) {
	target := c.target()
	if referenced := original.GetTarget(); referenced != nil && (referenced.GetAdapterId() != "" && referenced.GetAdapterId() != target.GetAdapterId() ||
		referenced.GetAdapterInstanceId() != target.GetAdapterInstanceId() || referenced.GetChatId() != target.GetChatId() ||
		referenced.GetThreadId() != target.GetThreadId() || referenced.GetAccountId() != "" && referenced.GetAccountId() != target.GetAccountId()) {
		segment.Snapshot = nil
		return segment, errcode.InvalidArgument.New("reference must belong to the current session and instance")
	}
	if segment.Snapshot != nil {
		return segment, nil
	}

	snapshot, err := c.readMessageNode(original.GetOriginalPlatformMessageId())
	segment.Snapshot = snapshot
	return segment, err
}

// readMessageNode reads one platform message so partial responses cannot shift node positions.
// It can return the message together with an error about content nested in it.
func (c *invocation) readMessageNode(id string) (*message.ForwardItem, error) {
	query := message.ForwardSegment{Items: []message.ForwardItem{{PlatformMessageID: id}}}
	items, err := registry.CallReadNodes(c.ctx, nil, c.target(), query, c.inbound)
	if len(items) == 1 {
		return &items[0], err
	}
	if err != nil {
		return nil, err
	}
	return nil, errcode.Internal.New("adapter returned an unexpected number of nodes for one message")
}
