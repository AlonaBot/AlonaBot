// Package operators 维护管理员名单与全局拒绝名单。
package operators

import (
	"context"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

// AddAdmin 保存用户字符串并立即发布新的 Core Admin 列表。
func (s *Roster) AddAdmin(ctx context.Context, user string) error {
	return s.editAdmin(ctx, user, true)
}

// RemoveAdmin 移除用户字符串并立即发布新的 Core Admin 列表。
func (s *Roster) RemoveAdmin(ctx context.Context, user string) error {
	return s.editAdmin(ctx, user, false)
}

// Admins 从当前策略读取排序后的 Core Admin 用户字符串。
func (s *Roster) Admins(ctx context.Context) []string {
	s.AdminLock.Lock()
	defer s.AdminLock.Unlock()
	result := make([]string, 0)
	for _, admin := range s.Policy.Admins() {
		result = append(result, admin.AdapterID+":"+admin.UserID)
	}
	return result
}

// editAdmin 校验平台与用户标识，再更新持久化的 Core Admin 名单。
func (s *Roster) editAdmin(ctx context.Context, user string, add bool) error {
	// 1. 核对请求仍有效，并把管理员标识解析为可写入设置的平台和用户。
	if err := ctx.Err(); err != nil {
		return problem.Failure(err)
	}
	adapterID, userID, found := strings.Cut(user, ":")
	if !found || adapterID == "" || userID == "" {
		return problem.Invalid("admin must be <adapter_id>:<external_user_id>")
	}
	if !ValidAdapterID(adapterID) {
		return problem.Invalid("invalid admin adapter ID")
	}

	// 2. 在管理员锁内从当前名单计算并写入新名单。写回设置和更新内存列表共用一把锁，后来的管理请求只会读到成对状态。
	s.AdminLock.Lock()
	defer s.AdminLock.Unlock()
	users := make([]string, 0)
	for _, admin := range s.Settings.Settings().Admins {
		users = append(users, admin.String())
	}
	if add && !slices.Contains(users, user) {
		users = append(users, user)
	} else if !add {
		users = slices.DeleteFunc(users, func(value string) bool { return value == user })
	}
	return problem.Failure(s.updateSettings(func(doc *settings.Document) error { return doc.Set([]string{"admins"}, users) }))
}

// UpdateSettings 在管理员锁内修改设置文件，并按发布后的名单更新策略。
// Update 会重读磁盘，因此修改其他设置时也可能带入新的管理员名单。
func (s *Roster) UpdateSettings(edit func(*settings.Document) error) error {
	s.AdminLock.Lock()
	defer s.AdminLock.Unlock()
	return s.updateSettings(edit)
}

// updateSettings 要求调用方持有 AdminLock。Rename 后的目录同步错误仍会发布设置快照，
// 因此总是按当前有效设置更新策略，再报告写入结果。
func (s *Roster) updateSettings(edit func(*settings.Document) error) error {
	err := s.Settings.Update(edit)
	admins := make([]policy.Admin, 0)
	for _, admin := range s.Settings.Settings().Admins {
		admins = append(admins, policy.Admin{AdapterID: admin.AdapterID, UserID: admin.UserID})
	}
	s.Policy.SetAdmins(admins)
	return err
}

// ValidAdapterID 用插件 ID 规则检查平台 ID 的字符和长度，保留实际平台 ID。
func ValidAdapterID(id string) bool {
	// 等长替换让 PluginID 只走本地规则，不改变实际平台 ID。
	_, err := validate.PluginID(strings.Replace(id, "-", "_", 1))
	return err == nil
}
