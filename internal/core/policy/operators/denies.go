package operators

import (
	"context"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

var escapeChat = strings.NewReplacer("%", "%25", "#", "%23")

// GlobalDenies 表示按用户和会话分组的全局拒绝名单。
type GlobalDenies struct {
	Users []string `json:"users"`
	Chats []string `json:"chats"`
}

// Denies 将持久化拒绝记录按用户和会话分组，保留读取错误。
func (s *Roster) Denies(ctx context.Context) (GlobalDenies, error) {
	entries, err := s.Policy.Denies(ctx)
	result := GlobalDenies{Users: []string{}, Chats: []string{}}
	for _, entry := range entries {
		if entry.Kind == policy.DenyUser {
			result.Users = append(result.Users, entry.AdapterID+":"+entry.SubjectID)
		} else {
			result.Chats = append(result.Chats, entry.AdapterID+":"+escapeChat.Replace(entry.SubjectID))
		}
	}
	return result, err
}

// UpdateDenies 校验用户和会话列表后，在管理员锁内执行全局拒绝名单的删除或全量替换。
func (s *Roster) UpdateDenies(ctx context.Context, request GlobalDenies, remove bool) error {
	// 1. 将用户和会话标识解析为全局拒绝项，全部校验通过后才修改策略。
	if request.Users == nil || request.Chats == nil {
		return problem.Invalid("users and chats arrays are required")
	}
	wanted := make([]policy.Deny, 0, len(request.Users)+len(request.Chats))
	for _, group := range []struct {
		kind   policy.DenySubject
		values []string
	}{{policy.DenyUser, request.Users}, {policy.DenyChat, request.Chats}} {
		for _, value := range group.values {
			adapter, subject, err := parseSubject(value, group.kind == policy.DenyChat)
			if err != nil {
				return err
			}
			wanted = append(wanted, policy.Deny{Kind: group.kind, AdapterID: adapter, SubjectID: subject})
		}
	}

	// 2. 在管理锁内删除指定项或替换全量名单。
	s.AdminLock.Lock()
	defer s.AdminLock.Unlock()
	if remove {
		for _, entry := range wanted {
			if err := s.Policy.Undeny(ctx, entry.Kind, entry.AdapterID, entry.SubjectID); err != nil {
				return err
			}
		}
		return nil
	}

	// 先增加限制再解除旧项；任一持久化错误立即返回，保留已经提交的实际状态。
	current, err := s.Policy.Denies(ctx)
	if err != nil {
		return err
	}
	for _, entry := range wanted {
		if err := s.Policy.Deny(ctx, entry.Kind, entry.AdapterID, entry.SubjectID); err != nil {
			return err
		}
	}

	for _, entry := range current {
		if !slices.Contains(wanted, entry) {
			if err := s.Policy.Undeny(ctx, entry.Kind, entry.AdapterID, entry.SubjectID); err != nil {
				return err
			}
		}
	}
	return nil
}

// parseSubject 解析平台和外部标识，并按用户或会话规则校验主体。
func parseSubject(value string, chat bool) (string, string, error) {
	adapterID, subject, found := strings.Cut(value, ":")
	if !found || subject == "" {
		return "", "", problem.Invalid("subject must be <adapter_id>:<external_id>")
	}
	if !ValidAdapterID(adapterID) {
		return "", "", problem.Invalid("invalid subject adapter ID")
	}
	if chat {
		_, _, id, thread, err := message.ParseSID(value)
		if err != nil {
			return "", "", problem.Invalid(err.Error())
		}
		if thread != "" {
			return "", "", problem.Invalid("chat deny must not contain a thread")
		}
		chatType, _, _ := strings.Cut(subject, ":")
		subject = chatType + ":" + id
	}
	return adapterID, subject, nil
}
