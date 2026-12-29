package chats

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/shared/httpapi"
)

// RegisterConversations 注册已安装插件的会话目录与条目查询。
func (s *Handler) RegisterConversations(mux *http.ServeMux) {
	mux.HandleFunc("GET "+httpapi.Prefix+"/plugins/{id}/conversations", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.Service.ListConversations(r.Context(), r.PathValue("id"))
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

	// 2. 委托领域服务确认组件已安装后清除会话。
	err = s.Service.DeleteConversation(r.Context(), id, key)
	response.Respond(w, struct{}{}, err)
	return true
}
