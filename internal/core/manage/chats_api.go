package manage

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

const defaultChatLimit = 50
const chatPageMultiplier = 10

type chatSummary struct {
	Session      string    `json:"session"`
	Title        string    `json:"title"`
	ChatType     string    `json:"chat_type"`
	InstanceID   string    `json:"instance_id"`
	LastActiveAt time.Time `json:"last_active_at"`
}

// chats 按查询条件分页返回已观察到的平台会话。
func (s *Service) chats(w http.ResponseWriter, r *http.Request) {
	// 1. 解析分页和会话类型，按 Core 配置限制每页会话数量。
	query := r.URL.Query()
	offset, limit := 0, defaultChatLimit
	for _, parameter := range []struct {
		name  string
		value *int
	}{{"offset", &offset}, {"limit", &limit}} {
		if query.Has(parameter.name) {
			value, err := strconv.Atoi(query.Get(parameter.name))
			if err != nil || value < 0 || (parameter.name == "limit" && value == 0) {
				respond(w, nil, invalid(parameter.name+" must be a valid pagination integer"))
				return
			}
			*parameter.value = value
		}
	}

	chatType := query.Get("chat_type")
	if chatType != "" && chatType != "private" && chatType != "group" && chatType != "channel" && chatType != "other" {
		respond(w, nil, invalid("unknown chat_type"))
		return
	}
	limit = min(limit, s.opt.Options.PageSize()*chatPageMultiplier)

	// 2. 使用状态库的 Unicode 搜索和排序取得全部匹配，以便报告准确的 Total。
	chats, _, err := s.opt.Store.Chats(r.Context(), state.ChatQuery{Search: query.Get("q"), AdapterID: query.Get("adapter_id"), ChatType: chatType})
	if err != nil {
		respond(w, nil, err)
		return
	}

	// 3. 在匹配结果上取当前页，并为每个会话构造可返回的标识。
	start := min(offset, len(chats))
	end := start + min(limit, len(chats)-start)
	result := make([]chatSummary, 0, end-start)
	for _, chat := range chats[start:end] {
		result = append(result, chatSummary{message.SessionFromProto(&pb.Target{AdapterInstanceId: chat.InstanceID, ChatId: chat.ChatID}), chat.Title, chat.ChatType, chat.InstanceID, chat.LastSeen})
	}
	respond(w, struct {
		Chats []chatSummary `json:"chats"`
		Total int           `json:"total"`
	}{result, len(chats)}, nil)
}

// deleteChat 删除指定会话的单独配置文件绑定及聊天目录记录，保留实例缺省绑定。
func (s *Service) deleteChat(w http.ResponseWriter, r *http.Request) {
	session := strings.TrimSpace(r.URL.Query().Get("session"))
	instance := strings.TrimSpace(r.URL.Query().Get("instance"))
	if session == "" {
		respond(w, nil, invalid("session is required"))
		return
	}
	owner, _, chatID, _, err := message.ParseSID(session)
	if err != nil {
		respond(w, nil, invalid(err.Error()))
		return
	}
	if instance != "" && instance != owner {
		respond(w, nil, invalid("session does not match the instance"))
		return
	}
	_, rest, _ := strings.Cut(session, ":")
	chatType, _, _ := strings.Cut(rest, ":")

	// 1. 先解除该会话的单独配置文件绑定，以免留下孤立配置。
	if err := s.opt.Store.DeleteSessionProfileAssignments(r.Context(), owner, session); err != nil {
		respond(w, nil, err)
		return
	}

	// 2. 移除聊天目录条目并刷新命令。此步失败时，已删除的绑定不恢复。
	if err := s.opt.Store.DeleteChat(r.Context(), state.ChatKey{InstanceID: owner, ChatID: chatType + ":" + chatID}); err != nil {
		respond(w, nil, err)
		return
	}
	if s.opt.Router != nil {
		s.opt.Router.CommandsChanged()
	}
	respond(w, struct{}{}, nil)
}
