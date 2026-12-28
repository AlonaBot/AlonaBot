package chats

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/conversation"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

type conversationSummary struct {
	Key       string    `json:"key"`
	Entries   int       `json:"entries"`
	UpdatedAt time.Time `json:"updated_at"`
}

// RegisterConversations 注册已安装插件的会话目录与条目查询。
func (s *Handler) RegisterConversations(mux *http.ServeMux) {
	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/conversations", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, err := s.Catalog.Installed(r.Context(), id); err != nil {
			response.Respond(w, nil, err)
			return
		}
		summaries, err := conversation.New(s.Store.Conversation).List(r.Context(), id)
		result := make([]conversationSummary, 0, len(summaries))
		for _, summary := range summaries {
			result = append(result, conversationSummary{summary.Key, summary.Entries, summary.UpdatedAt})
		}
		response.Respond(w, result, err)
	})
}

// DeleteConversation 在 ServeMux 清理路径前接收不透明的会话键，保留斜杠、冒号及点段。
// 请求匹配后接管 HTTP 响应并返回 true；认证和 CSRF 由外层入口负责。
func (s *Handler) DeleteConversation(w http.ResponseWriter, r *http.Request, path string) bool {
	if r.Method != http.MethodDelete {
		return false
	}
	parts := strings.Split(path, "/")
	if len(parts) != 3 || parts[1] != "conversations" {
		return false
	}

	// 1. Require 已完成认证和 CSRF 检查；只解码一次，键值原样交给会话服务。
	id, err := url.PathUnescape(parts[0])
	if err != nil {
		response.Respond(w, nil, problem.Invalid("invalid plugin path"))
		return true
	}
	key, err := url.PathUnescape(parts[2])
	if err != nil {
		response.Respond(w, nil, problem.Invalid("invalid conversation path"))
		return true
	}

	// 2. 确认组件已安装后清除会话。
	if _, err := s.Catalog.Installed(r.Context(), id); err != nil {
		response.Respond(w, nil, err)
		return true
	}
	err = conversation.New(s.Store.Conversation).Clear(r.Context(), id, key)
	if err != nil {
		// 会话服务的键校验返回普通错误；在进入状态库前的失败按请求错误呈现。
		// 会话键由服务校验，保留服务给出的完整错误文本。
		if !conversation.ValidKey(key) {
			err = problem.Invalid(err.Error())
		}
	}
	response.Respond(w, struct{}{}, err)
	return true
}
