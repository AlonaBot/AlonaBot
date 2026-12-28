// Package chats 提供会话记录的管理入口。
package chats

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	input "github.com/AlonaBot/AlonaBot/internal/api/internal/request"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
)

const defaultChatLimit = 50

const chatPageMultiplier = 10

type chatSummary struct {
	Session      string    `json:"session"`
	Title        string    `json:"title"`
	ChatType     string    `json:"chat_type"`
	AdapterID    string    `json:"adapter_id"`
	InstanceID   string    `json:"instance_id"`
	LastActiveAt time.Time `json:"last_active_at"`
}

// List 按查询条件分页返回已观察到的平台会话。
func (s *Handler) List(w http.ResponseWriter, r *http.Request) {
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
				response.Respond(w, nil, problem.Invalid(parameter.name+" must be a valid pagination integer"))
				return
			}
			*parameter.value = value
		}
	}

	chatType := query.Get("chat_type")
	if chatType != "" && chatType != message.ChatNamePrivate && chatType != message.ChatNameGroup && chatType != message.ChatNameChannel && chatType != message.ChatNameOther {
		response.Respond(w, nil, problem.Invalid("unknown chat_type"))
		return
	}
	limit = min(limit, s.Options.PageSize()*chatPageMultiplier)

	// 2. 使用状态库的 Unicode 搜索和排序取得全部匹配，以便报告准确的 Total。
	chats, _, err := s.Store.Chat.List(r.Context(), chat.Query{Search: query.Get("q"), AdapterID: query.Get("adapter_id"), ChatType: chatType})
	if err != nil {
		response.Respond(w, nil, err)
		return
	}

	// 3. 在匹配结果上取当前页，并为每个会话构造可返回的标识。
	start := min(offset, len(chats))
	end := start + min(limit, len(chats)-start)
	result := make([]chatSummary, 0, end-start)
	for _, chat := range chats[start:end] {
		target := &pb.Target{AdapterInstanceId: chat.InstanceID, ChatId: chat.ChatID}
		chatType, _, _ := strings.Cut(target.ChatId, ":")
		result = append(result, chatSummary{message.SessionFromProto(target), chat.Title, chatType, chat.AdapterID, target.AdapterInstanceId, chat.LastSeen})
	}
	response.Respond(w, struct {
		Chats []chatSummary `json:"chats"`
		Total int           `json:"total"`
	}{result, len(chats)}, nil)
}

// DeleteChat 删除指定会话的单独配置文件绑定及聊天目录记录，保留实例缺省绑定。
func (s *Handler) DeleteChat(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		response.Respond(w, nil, problem.Invalid("invalid query: "+err.Error()))
		return
	}
	if len(query) != 1 || len(query["session"]) != 1 {
		response.Respond(w, nil, problem.Invalid("provide only one session query parameter; it includes the instance"))
		return
	}

	session := query.Get("session")
	target, err := input.SessionTarget(session)
	if err != nil {
		response.Respond(w, nil, err)
		return
	}

	key := chat.Key{InstanceID: target.AdapterInstanceId, ChatID: target.ChatId}
	if err := s.Store.DeleteChat(r.Context(), key, session); err != nil {
		response.Respond(w, nil, err)
		return
	}
	if s.Router != nil {
		s.Router.CommandsChanged()
	}
	response.Respond(w, struct{}{}, nil)
}
