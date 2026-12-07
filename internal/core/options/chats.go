package options

import (
	"context"
	"fmt"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

// chats 以筛选条件或存储值查找会话，并将结果投影为选项。
func (s *Service) chats(ctx context.Context, from configschema.OptionsFrom, q Query) (Page, error) {
	if s.opt.Chats == nil {
		return Page{}, unavailable("options source is unavailable: core.chats")
	}
	query := state.ChatQuery{Search: q.Search, ChatType: from.Filter["chat_type"], AdapterID: from.Filter["adapter_id"], Limit: q.Limit}
	if len(q.Values) > 0 {
		query.Keys = make([]state.ChatKey, 0, len(q.Values))
		for _, value := range q.Values {
			if key, ok := chatKey(value); ok {
				query.Keys = append(query.Keys, key)
			}
		}
	}
	chats, more, err := s.opt.Chats(ctx, query)
	if err != nil {
		return Page{}, fmt.Errorf("%w: %w", unavailable("read chats"), err)
	}
	page := Page{Options: make([]Option, 0, len(chats)), More: more}
	for _, chat := range chats {
		label := chat.Title
		if label == "" {
			_, label, _ = strings.Cut(chat.ChatID, ":")
		}
		page.Options = append(page.Options, Option{Value: message.SessionFromProto(&pb.Target{AdapterInstanceId: chat.InstanceID, ChatId: chat.ChatID}), Label: label, Description: strings.TrimSpace(chat.AdapterID + " " + chat.ChatType)})
	}
	return page, nil
}

// chatKey 解析新会话值，目录只按实例和聊天查询。
func chatKey(value string) (state.ChatKey, bool) {
	instance, _, chatID, thread, err := message.ParseSID(value)
	if err != nil || thread != "" {
		return state.ChatKey{}, false
	}
	_, rest, _ := strings.Cut(value, ":")
	chatType, _, _ := strings.Cut(rest, ":")
	return state.ChatKey{InstanceID: instance, ChatID: chatType + ":" + chatID}, true
}
