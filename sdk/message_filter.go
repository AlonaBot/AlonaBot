package sdk

import (
	"errors"
	"fmt"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// Filter sets the message conditions Core checks before dispatching the route.
//
//	p.OnMessage().Filter(event.MessageFilter{ToMe: true}).Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("Hello!")
//	})
//
// The route's Rule callbacks run in the plugin process after Core dispatches it.
// Registration rejects a second filter or a filter with no conditions.
//
// See [Messages addressed to the bot].
//
// [Messages addressed to the bot]: https://alonabot.github.io/en/docs/advanced/matching#messages-addressed-to-the-bot
func (b *messageEventBuilder[C]) Filter(filter event.MessageFilter) *messageEventBuilder[C] {
	b.state.touch()
	if b.state.route.filter != nil {
		b.state.filterAgain = true
		return b
	}

	filter.ChatTypes = slices.Clone(filter.ChatTypes)
	b.state.route.filter = &filter
	return b
}

// checkMessageFilter accepts nil and rejects an empty filter or an unknown chat type.
func checkMessageFilter(f *event.MessageFilter) error {
	if f == nil {
		return nil
	}
	if !f.ToMe && len(f.ChatTypes) == 0 && f.WakeWordsConfig == "" && f.TriggersConfig == "" {
		return errors.New("empty message filter")
	}

	for _, chatType := range f.ChatTypes {
		switch chatType {
		case message.ChatPrivate, message.ChatGroup, message.ChatChannel:
		default:
			return fmt.Errorf("invalid message filter chat type %d", chatType)
		}
	}
	return nil
}

// messageFilterProto encodes the filter for Core, leaving an omitted filter nil.
func messageFilterProto(f *event.MessageFilter) *pb.MessageFilter {
	if f == nil {
		return nil
	}

	out := &pb.MessageFilter{ToMe: f.ToMe, WakeWordsConfig: f.WakeWordsConfig, TriggersConfig: f.TriggersConfig}
	for _, chatType := range f.ChatTypes {
		out.ChatTypes = append(out.ChatTypes, pb.ChatType(chatType))
	}
	return out
}
