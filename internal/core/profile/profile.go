// Package profile 保存并管理会话的配置文件与覆盖设置。
//
// [New] 从状态库与 Active schema 建立一次管理操作的快照；[Service.Resolve]
// 与 [Service.Overrides] 在内存中解析该快照。管理调用方串行化写入，读取 Active
// schema 到提交覆盖值期间持有对应插件的管理锁。
// 本包提供存储与管理，调用派发和 SDK 下发由调用方接入。
package profile

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
	"github.com/AlonaBot/AlonaBot/internal/core/state/chat"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/profile"
)

// Default 指定固定存在的基础配置文件 ID。
const Default = "default"
const maxNameRunes = 32

// Profile 标识配置文件的 ID、显示名称与颜色。
type Profile struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Summary 为配置文件附上聊天目录中使用它的会话数。
type Summary struct {
	Profile
	Sessions int `json:"sessions"`
}

// CommittedError 保留配置文件写入已提交后发生的错误。
type CommittedError struct {
	Err error
}

// Error 返回提交后失败的完整原因。
func (e *CommittedError) Error() string { return e.Err.Error() }

// Unwrap 交还提交后的原始错误。
func (e *CommittedError) Unwrap() error { return e.Err }

// Options 绑定同一个 Core 的状态、设置与 Active schema 读取入口。
type Options struct {
	Store    *state.Store
	Settings *settings.File
	Schema   func(context.Context, string) (*configschema.Schema, error) // 无 Active schema 时返回 nil, nil。
}

// Service 持有一次操作的配置文件快照；操作完成后重新构造以观察外部管理变更。
type Service struct {
	opt      Options
	snapshot profile.Snapshot
	installs []component.Install
	schemas  map[string]*configschema.Schema
}

// New 读取管理快照和已安装插件的 Active schema，读取错误原样返回。
func New(ctx context.Context, opt Options) (*Service, error) {
	s := &Service{opt: opt, schemas: make(map[string]*configschema.Schema)}
	if err := s.refresh(ctx); err != nil {
		return nil, err
	}
	installs, err := opt.Store.Component.Installs(ctx)
	if err != nil {
		return nil, err
	}
	s.installs = installs
	for _, in := range installs {
		if in.Uninstalled || in.Role != component.RolePlugin && in.Role != component.RoleAgent {
			continue
		}
		schema, err := opt.Schema(ctx, in.PluginID)
		if err != nil {
			return nil, err
		}
		s.schemas[in.PluginID] = schema
	}
	return s, nil
}

// refresh 读取状态库的新快照；读取失败时保留原快照。
func (s *Service) refresh(ctx context.Context) error {
	snapshot, err := s.opt.Store.Profile.Snapshot(ctx)
	if err != nil {
		return err
	}
	// 绑定以空串表示基础配置，状态库无法用外键约束其余方案 ID。
	type presetKey struct{ pluginID, presetID string }
	presets := make(map[presetKey]bool, len(snapshot.Presets))
	for _, preset := range snapshot.Presets {
		presets[presetKey{preset.PluginID, preset.ID}] = true
	}
	for _, binding := range snapshot.Plugins {
		if binding.PresetID != "" && !presets[presetKey{binding.PluginID, binding.PresetID}] {
			return fmt.Errorf("profile %q references missing preset %q for plugin %q", binding.ProfileID, binding.PresetID, binding.PluginID)
		}
	}
	slices.SortFunc(snapshot.Profiles, func(a, b profile.Profile) int { return cmp.Compare(a.Sequence, b.Sequence) })
	slices.SortFunc(snapshot.Presets, func(a, b profile.Preset) int {
		if c := cmp.Compare(a.PluginID, b.PluginID); c != 0 {
			return c
		}
		return cmp.Compare(a.Sequence, b.Sequence)
	})
	s.snapshot = snapshot
	return nil
}

// refreshAfterCommit 刷新已提交写入的快照，读取失败时保留提交状态和错误。
func (s *Service) refreshAfterCommit(ctx context.Context) error {
	if err := s.refresh(ctx); err != nil {
		return &CommittedError{Err: fmt.Errorf("refresh profile snapshot: %w", err)}
	}
	return nil
}

// find 从配置文件快照按 ID 获取配置文件，缺失时返回 NOT_FOUND。
func (s *Service) find(id string) (Profile, error) {
	for _, p := range s.snapshot.Profiles {
		if p.ID == id {
			return Profile{p.ID, p.Name, p.Color}, nil
		}
	}
	return Profile{}, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "profile not found: " + id}
}

// Resolve 按单独指定、实例缺省、default 的顺序解析快照中的配置文件。
func (s *Service) Resolve(instance, session string) Profile {
	id := profile.ResolveAssignment(s.snapshot.Assignments, instance, session)
	if id == "" {
		id = Default
	}
	for _, p := range s.snapshot.Profiles {
		if p.ID == id {
			return Profile{p.ID, p.Name, p.Color}
		}
	}
	panic("profile snapshot is missing a referenced profile") // 状态库外键与初始 default 行保证引用完整。
}

// List 按创建顺序列出配置文件基础信息，default 在首位，不扫描聊天目录。
func (s *Service) List() []Profile {
	result := make([]Profile, 0, len(s.snapshot.Profiles))
	for _, p := range s.snapshot.Profiles {
		result = append(result, Profile{p.ID, p.Name, p.Color})
	}
	return result
}

// ListWithSessions 按创建顺序列出配置文件并附带聊天目录中的实时会话数，供需要会话计数反馈的内部服务使用。
func (s *Service) ListWithSessions(ctx context.Context) ([]Summary, error) {
	chats, _, err := s.opt.Store.Chat.List(ctx, chat.Query{})
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int)
	for _, chat := range chats {
		counts[s.Resolve(chat.InstanceID, TargetSession(&pb.Target{AdapterInstanceId: chat.InstanceID, ChatId: chat.ChatID})).ID]++
	}
	result := make([]Summary, 0, len(s.snapshot.Profiles))
	for _, p := range s.snapshot.Profiles {
		result = append(result, Summary{Profile: Profile{p.ID, p.Name, p.Color}, Sessions: counts[p.ID]})
	}
	return result, nil
}

// validName 去除名称两端空白，并检查允许的字符数。
func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxNameRunes {
		return "", invalid("name must contain 1 to 32 Unicode code points")
	}
	return name, nil
}

// validColor 校验配置文件可选颜色元数据（非空时限制为 32 个以内可打印字符，不绑死特定前端色板）。
func validColor(color string) (string, error) {
	color = strings.TrimSpace(color)
	if utf8.RuneCountInString(color) > maxNameRunes {
		return "", invalid("color must contain at most 32 Unicode code points")
	}
	for _, r := range color {
		if unicode.IsControl(r) {
			return "", invalid("invalid profile color")
		}
	}
	return color, nil
}

// uniqueName 检查名称是否已被其他配置文件使用。
func (s *Service) uniqueName(name, except string) error {
	for _, p := range s.snapshot.Profiles {
		if p.Name == name && p.ID != except {
			return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_ALREADY_EXISTS, Message: "profile name already exists"}
		}
	}
	return nil
}

// Create 新建配置文件，可复制已有设置，保留来源配置文件的会话指定。提交后的刷新失败仍返回新配置文件。
func (s *Service) Create(ctx context.Context, name, color, copyFrom string) (Profile, error) {
	// 1. 校验显示属性和复制来源。
	name, err := validName(name)
	if err != nil {
		return Profile{}, err
	}
	color, err = validColor(color)
	if err != nil {
		return Profile{}, err
	}
	if err := s.uniqueName(name, ""); err != nil {
		return Profile{}, err
	}
	if copyFrom != "" {
		if _, err := s.find(copyFrom); err != nil {
			return Profile{}, err
		}
	}

	// 2. 用新 ID 提交创建，任一插件的复制结果超限即回滚。
	row := profile.Profile{ID: rand.Text(), Name: name, Color: color}
	if err := s.opt.Store.Profile.Create(ctx, row, copyFrom, s.validateCopiedOverrides); err != nil {
		return Profile{}, err
	}

	// 3. 返回已提交的配置文件，供调用方处理快照刷新失败。
	return Profile{row.ID, row.Name, row.Color}, s.refreshAfterCommit(ctx)
}

// Rename 修改给出的名称或颜色，省略的项保持原值。
func (s *Service) Rename(ctx context.Context, id string, name, color *string) error {
	if _, err := s.find(id); err != nil {
		return err
	}
	if name != nil {
		trimmed, err := validName(*name)
		if err != nil {
			return err
		}
		if err := s.uniqueName(trimmed, id); err != nil {
			return err
		}
		name = &trimmed
	}
	if color != nil {
		trimmed, err := validColor(*color)
		if err != nil {
			return err
		}
		color = &trimmed
	}
	if err := s.opt.Store.Profile.Update(ctx, id, name, color); err != nil {
		return err
	}
	return s.refreshAfterCommit(ctx)
}

// Delete 删除配置文件及其指定，使会话回到下一级选择；default 返回 INVALID_ARGUMENT。
func (s *Service) Delete(ctx context.Context, id string) error {
	if _, err := s.find(id); err != nil {
		return err
	}
	if id == Default {
		return invalid("default profile cannot be deleted")
	}
	if err := s.opt.Store.Profile.Delete(ctx, id); err != nil {
		return err
	}
	return s.refreshAfterCommit(ctx)
}

// plugin 按 ID 查找已安装组件，缺失时返回 NOT_FOUND。
func (s *Service) plugin(id string) (component.Install, error) {
	for _, in := range s.installs {
		if in.PluginID == id && !in.Uninstalled {
			if in.Role != component.RolePlugin && in.Role != component.RoleAgent {
				return in, invalid("profile settings require a plugin or agent")
			}
			return in, nil
		}
	}
	return component.Install{}, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "plugin not found: " + id}
}

// invalid 构造无效配置文件参数的协议错误。
func invalid(message string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: message}
}
