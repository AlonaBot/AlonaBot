// Package chat 提供已观察平台会话目录与插件延续对话的查询和清理服务。
//
// 包的组成：[Service] 聚合聊天目录与延续对话操作，[Summary] 与 [ListResult] 描述会话分页结果，
// [ConversationSummary] 描述单个插件的延续对话摘要，[CommandNotifier] 在会话绑定变化后通知路由刷新菜单。
package chat

import (
	"context"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/conversation"
	"github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	statechat "github.com/AlonaBot/AlonaBot/internal/core/state/chat"
)

const (
	defaultChatLimit   = 50
	chatPageMultiplier = 10
)

// CommandNotifier 在会话配置绑定变化后通知路由刷新实例命令菜单。
type CommandNotifier interface {
	CommandsChanged()
}

// Service 按聊天目标查询或删除会话目录与插件延续对话。
type Service struct {
	Store   *state.Store
	Options *options.Service
	Router  CommandNotifier
	Catalog *catalog.Reader
}

// ListQuery 指定平台会话目录的筛选与分页条件。
type ListQuery struct {
	Search    string
	AdapterID string
	ChatType  string
	Offset    int
	Limit     int // 为 0 时使用默认页长。
}

// Summary 描述一条已观察到的平台会话。
type Summary struct {
	Session      string    `json:"session"`
	Title        string    `json:"title"`
	ChatType     string    `json:"chat_type"`
	AdapterID    string    `json:"adapter_id"`
	InstanceID   string    `json:"instance_id"`
	LastActiveAt time.Time `json:"last_active_at"`
}

// ListResult 返回分页后的会话列表与匹配总数。
type ListResult struct {
	Chats []Summary `json:"chats"`
	Total int       `json:"total"`
}

// ConversationSummary 描述单个插件延续对话的键、条目数与更新时间。
type ConversationSummary struct {
	Key       string    `json:"key"`
	Entries   int       `json:"entries"`
	UpdatedAt time.Time `json:"updated_at"`
}

// List 按查询条件分页返回已观察到的平台会话。
func (s *Service) List(ctx context.Context, query ListQuery) (ListResult, error) {
	// 1. 核对分页参数与会话类型，并按 Core 配置限制单页数量。
	if query.Offset < 0 {
		return ListResult{}, problem.Invalid("offset must be a valid pagination integer")
	}
	if query.Limit < 0 {
		return ListResult{}, problem.Invalid("limit must be a valid pagination integer")
	}
	limit := query.Limit
	if limit == 0 {
		limit = defaultChatLimit
	}
	if query.ChatType != "" && query.ChatType != message.ChatNamePrivate && query.ChatType != message.ChatNameGroup && query.ChatType != message.ChatNameChannel && query.ChatType != message.ChatNameOther {
		return ListResult{}, problem.Invalid("unknown chat_type")
	}
	limit = min(limit, s.Options.PageSize()*chatPageMultiplier)

	// 2. 使用状态库的 Unicode 搜索和排序取得全部匹配，以便报告准确的 Total。
	chats, _, err := s.Store.Chat.List(ctx, statechat.Query{Search: query.Search, AdapterID: query.AdapterID, ChatType: query.ChatType})
	if err != nil {
		return ListResult{}, err
	}

	// 3. 在匹配结果上取当前页，并为每个会话构造可返回的标识。
	start := min(query.Offset, len(chats))
	end := start + min(limit, len(chats)-start)
	result := make([]Summary, 0, end-start)
	for _, entry := range chats[start:end] {
		target := &pb.Target{AdapterInstanceId: entry.InstanceID, ChatId: entry.ChatID}
		chatType, _, _ := strings.Cut(target.ChatId, ":")
		result = append(result, Summary{
			Session:      message.SessionFromProto(target),
			Title:        entry.Title,
			ChatType:     chatType,
			AdapterID:    entry.AdapterID,
			InstanceID:   target.AdapterInstanceId,
			LastActiveAt: entry.LastSeen,
		})
	}
	return ListResult{Chats: result, Total: len(chats)}, nil
}

// Delete 删除指定会话的单独配置文件绑定及聊天目录记录，保留实例缺省绑定。
func (s *Service) Delete(ctx context.Context, session string) error {
	instance, _, chatID, _, err := message.ParseSID(session)
	if err != nil {
		return problem.Invalid(err.Error())
	}
	_, rest, _ := strings.Cut(session, ":")
	chatType, _, _ := strings.Cut(rest, ":")

	key := statechat.Key{InstanceID: instance, ChatID: chatType + ":" + chatID}
	if err := s.Store.DeleteChat(ctx, key, session); err != nil {
		return err
	}
	if s.Router != nil {
		s.Router.CommandsChanged()
	}
	return nil
}

// ListConversations 确认插件已安装后，按会话键字典序列出其延续对话摘要。
func (s *Service) ListConversations(ctx context.Context, pluginID string) ([]ConversationSummary, error) {
	if _, err := s.Catalog.Installed(ctx, pluginID); err != nil {
		return nil, err
	}
	summaries, err := conversation.New(s.Store.Conversation).List(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	result := make([]ConversationSummary, 0, len(summaries))
	for _, summary := range summaries {
		result = append(result, ConversationSummary{
			Key:       summary.Key,
			Entries:   summary.Entries,
			UpdatedAt: summary.UpdatedAt,
		})
	}
	return result, nil
}

// DeleteConversation 确认插件已安装后清空指定键的延续对话。
func (s *Service) DeleteConversation(ctx context.Context, pluginID, key string) error {
	if _, err := s.Catalog.Installed(ctx, pluginID); err != nil {
		return err
	}
	err := conversation.New(s.Store.Conversation).Clear(ctx, pluginID, key)
	if err != nil && !conversation.ValidKey(key) {
		// 会话服务的键校验返回普通错误；进入状态库前的失败按请求错误呈现，保留原错误文本。
		return problem.Invalid(err.Error())
	}
	return err
}
