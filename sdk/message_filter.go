package sdk

import (
	"errors"
	"fmt"
	"slices"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/sdk/event"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

// MessageFilter 保留消息过滤声明的类型身份。
//
// Deprecated: 使用 event.MessageFilter。
type MessageFilter = event.MessageFilter

// Filter adds Core message filtering before the SDK runs the route rules.
//
//	p.OnMessage().Filter(event.MessageFilter{ToMe: true}).Handle(reply)
//
// Registration rejects a second filter or a filter with no conditions.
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

// checkMessageFilter 接受未声明的过滤条件，拒绝空声明和未知会话类型。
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

// messageFilterProto 转换供 Core 使用的过滤条件，未声明时保留 nil。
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
