package profile

import (
	"context"
	"fmt"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

const (
	sessionAccessAll   = "all"
	sessionAccessAllow = "allow"
	sessionAccessDeny  = "deny"
	maxAccessSessions  = 1000
)

// SessionAccess 是配置文件的会话访问模式与完整列表。
type SessionAccess struct {
	Mode     string   `json:"mode"`
	Sessions []string `json:"sessions"`
}

// SessionAccess 读取指定配置文件的设置，缺省时返回 all 和空列表。
func (s *Service) SessionAccess(ctx context.Context, id string) (SessionAccess, error) {
	if _, err := s.find(id); err != nil {
		return SessionAccess{}, err
	}
	row, err := s.opt.Store.ProfileSessionAccess(ctx, id)
	if err != nil {
		return SessionAccess{}, err
	}
	if row.Mode == "" {
		row.Mode = sessionAccessAll
	}

	sessions := make([]string, 0, len(row.Sessions))
	for _, entry := range row.Sessions {
		sessions = append(sessions, entry.Session)
	}
	return SessionAccess{Mode: row.Mode, Sessions: sessions}, nil
}

// PutSessionAccess 校验并替换指定配置文件的模式和列表，保留条目的原顺序。
func (s *Service) PutSessionAccess(ctx context.Context, id string, access SessionAccess) error {
	// 1. 校验 Profile、访问模式和列表长度，再接受其中的会话条目。
	if _, err := s.find(id); err != nil {
		return err
	}
	switch access.Mode {
	case sessionAccessAll, sessionAccessAllow, sessionAccessDeny:
	default:
		return invalid("mode must be all, allow or deny")
	}
	if len(access.Sessions) > maxAccessSessions {
		return invalid(fmt.Sprintf("received %d sessions; submit at most %d", len(access.Sessions), maxAccessSessions))
	}

	// 2. 校验条目并按首次出现的顺序去重，形成完整替换列表。
	unique := make(map[string]bool, len(access.Sessions))
	sessions := make([]state.ProfileSession, 0, len(access.Sessions))
	settings := s.opt.Settings.Settings()
	for _, session := range access.Sessions {
		instance, _, _, _, err := message.ParseSID(session)
		if err != nil {
			return invalid(err.Error())
		}
		if !settings.HasInstance(instance) {
			return missingInstance(instance)
		}

		if !unique[session] {
			sessions = append(sessions, state.ProfileSession{Instance: instance, Session: session})
			unique[session] = true
		}
	}

	// 3. 将模式和完整列表一起交给状态库保存。
	return s.opt.Store.PutProfileSessionAccess(ctx, state.ProfileSessionAccess{ProfileID: id, Mode: access.Mode, Sessions: sessions})
}

// SessionDenied 判断可信目标是否被它实际选中的配置文件拒绝。
func SessionDenied(ctx context.Context, store *state.Store, target *pb.Target) (bool, error) {
	if target.GetChatId() == "" {
		return false, nil
	}
	entry := state.ProfileSession{Instance: target.GetAdapterInstanceId(), Session: TargetSession(target)}
	access, err := store.SessionProfileAccess(ctx, entry.Instance, entry.Session, Default)
	if err != nil {
		return false, err
	}
	switch access.Mode {
	case sessionAccessAllow:
		return !slices.Contains(access.Sessions, entry), nil
	case sessionAccessDeny:
		return slices.Contains(access.Sessions, entry), nil
	default:
		return false, nil
	}
}
