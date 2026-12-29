// Package chats 提供会话记录的管理入口。
package chats

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	corechat "github.com/AlonaBot/AlonaBot/internal/core/chat"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// List 按查询条件分页返回已观察到的平台会话。
func (s *Handler) List(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	offset, limit := 0, 0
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

	result, err := s.Service.List(r.Context(), corechat.ListQuery{
		Search:    query.Get("q"),
		AdapterID: query.Get("adapter_id"),
		ChatType:  query.Get("chat_type"),
		Offset:    offset,
		Limit:     limit,
	})
	response.Respond(w, result, err)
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

	err = s.Service.Delete(r.Context(), query.Get("session"))
	response.Respond(w, struct{}{}, err)
}
