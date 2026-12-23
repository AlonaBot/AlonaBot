package profile

import (
	"context"
	"encoding/json"

	"github.com/AlonaBot/AlonaBot/internal/core/settings"
)

// Reply 按键保存回复覆盖；nil 跟随 default。
type Reply struct {
	CommandDenied    *bool   `json:"command_denied"`
	MentionSender    *bool   `json:"mention_sender"`
	Quote            *bool   `json:"quote"`
	Prefix           *string `json:"prefix"`
	ForwardThreshold *int    `json:"forward_threshold"`
}

// Platform 保存命令前缀和回复设置覆盖，nil 前缀跟随 default。
type Platform struct {
	CommandPrefixes *[]string `json:"command_prefixes"`
	Reply           Reply     `json:"reply"`
}

// Platform 返回已保存的覆盖；default 返回 Core 设置的完整值。
func (s *Service) Platform(id string) (Platform, error) {
	if _, err := s.find(id); err != nil {
		return Platform{}, err
	}
	if id == Default {
		current := s.opt.Settings.Settings()
		return Platform{CommandPrefixes: &current.CommandPrefixes, Reply: Reply{CommandDenied: &current.Reply.CommandDenied, MentionSender: &current.Reply.MentionSender, Quote: &current.Reply.Quote, Prefix: &current.Reply.Prefix, ForwardThreshold: &current.Reply.ForwardThreshold}}, nil
	}
	for _, row := range s.snapshot.Profiles {
		if row.ID == id {
			var platform Platform
			err := json.Unmarshal([]byte(row.PlatformSettings), &platform)
			return platform, err
		}
	}
	return Platform{}, nil
}

// EffectivePlatform 按键合并已保存的覆盖与当前 default 平台设置。
func (s *Service) EffectivePlatform(id string) (prefixes []string, reply settings.Reply, err error) {
	platform, err := s.Platform(id)
	if err != nil {
		return nil, settings.Reply{}, err
	}
	current := s.opt.Settings.Settings()
	prefixes, reply = current.CommandPrefixes, current.Reply
	if platform.CommandPrefixes != nil {
		prefixes = *platform.CommandPrefixes
	}
	if platform.Reply.CommandDenied != nil {
		reply.CommandDenied = *platform.Reply.CommandDenied
	}
	if platform.Reply.MentionSender != nil {
		reply.MentionSender = *platform.Reply.MentionSender
	}
	if platform.Reply.Quote != nil {
		reply.Quote = *platform.Reply.Quote
	}
	if platform.Reply.Prefix != nil {
		reply.Prefix = *platform.Reply.Prefix
	}
	if platform.Reply.ForwardThreshold != nil {
		reply.ForwardThreshold = *platform.Reply.ForwardThreshold
	}
	return prefixes, reply, nil
}

// PutPlatform 整体替换平台覆盖；default 的完整设置写回 core_config.json。
func (s *Service) PutPlatform(ctx context.Context, id string, platform Platform) error {
	// 1. 核对 Profile 与平台字段，以相同输入约束处理默认和非默认 Profile。
	if _, err := s.find(id); err != nil {
		return err
	}
	if platform.CommandPrefixes != nil && len(*platform.CommandPrefixes) == 0 {
		return invalid("command_prefixes must not be empty")
	}
	if threshold := platform.Reply.ForwardThreshold; threshold != nil && *threshold < 0 {
		return invalid("reply.forward_threshold must not be negative")
	}

	// 2. default 逐键写入，旧客户端省略或传 null 时保留磁盘上的 command_denied。
	if id == Default {
		reply := platform.Reply
		if platform.CommandPrefixes == nil || reply.MentionSender == nil || reply.Quote == nil || reply.Prefix == nil || reply.ForwardThreshold == nil {
			return invalid("default platform settings require command_prefixes, mention_sender, quote, prefix and forward_threshold")
		}
		return s.opt.Settings.Update(func(doc *settings.Document) error {
			if err := doc.Set([]string{"command_prefixes"}, *platform.CommandPrefixes); err != nil {
				return err
			}
			for _, field := range []struct {
				key   string
				value any
			}{
				{"mention_sender", *reply.MentionSender}, {"quote", *reply.Quote},
				{"prefix", *reply.Prefix}, {"forward_threshold", *reply.ForwardThreshold},
			} {
				if err := doc.Set([]string{"reply", field.key}, field.value); err != nil {
					return err
				}
			}
			if reply.CommandDenied != nil {
				return doc.Set([]string{"reply", "command_denied"}, *reply.CommandDenied)
			}
			return nil
		})
	}

	// 3. 其他 Profile 只保存自己的覆盖，提交后回读快照。
	archive, err := s.History(id)
	if err != nil {
		return err
	}
	return s.savePlatform(ctx, id, platform, archive)
}

// Archive 保存单个配置文件的归档开关和正文保留上限。
type Archive struct {
	Enabled    bool   `json:"enabled"`
	Days       uint32 `json:"days"`        // 缺省保留 30 天。
	PerSession uint32 `json:"per_session"` // 零值不限条数。
}

const defaultArchiveDays = 30

// History 读取当前配置文件独立的归档策略。
func (s *Service) History(id string) (Archive, error) {
	if _, err := s.find(id); err != nil {
		return Archive{}, err
	}
	for _, row := range s.snapshot.Profiles {
		if row.ID == id {
			return decodeArchive(row.PlatformSettings)
		}
	}
	panic("profile snapshot changed")
}

// decodeArchive 解析平台设置中的归档字段，缺省关闭。
func decodeArchive(raw string) (Archive, error) {
	var value struct {
		History Archive `json:"history"`
	}
	err := json.Unmarshal([]byte(raw), &value)
	if value.History.Days == 0 {
		value.History.Days = defaultArchiveDays
	}
	return value.History, err
}

// PutHistory 只替换归档设置，保留非默认配置文件的平台覆盖。
func (s *Service) PutHistory(ctx context.Context, id string, a Archive) error {
	p, err := s.Platform(id)
	if err != nil {
		return err
	}
	if id == Default {
		p = Platform{}
	}
	return s.savePlatform(ctx, id, p, a)
}

// savePlatform 将两个管理入口的设置一起保存。
func (s *Service) savePlatform(ctx context.Context, id string, p Platform, a Archive) error {
	raw, err := json.Marshal(struct {
		Platform
		History Archive `json:"history"`
	}{p, a})
	if err != nil {
		return err
	}
	if err := s.opt.Store.Profile.PutPlatform(ctx, id, string(raw)); err != nil {
		return err
	}

	return s.refreshAfterCommit(ctx)
}
