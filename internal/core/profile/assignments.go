package profile

import (
	"cmp"
	"context"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/message"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

// TargetSession 返回配置文件指派及访问列表共用的完整会话字符串。
func TargetSession(target *pb.Target) string { return message.SessionFromProto(target) }

// Assignment 表示一个会话的显式指定。
type Assignment struct {
	Instance string `json:"instance"`
	Session  string `json:"session"`
	Profile  string `json:"profile"`
}

// Assignments 列出实例缺省与会话的显式指定，空集合始终编码为 {} 与 []。
type Assignments struct {
	Instances map[string]string `json:"instances"`
	Sessions  []Assignment      `json:"sessions"`
}

// Assignments 返回快照中的显式指定，不展开继承值。
func (s *Service) Assignments() Assignments {
	result := Assignments{Instances: map[string]string{}, Sessions: []Assignment{}}
	for _, a := range s.snapshot.Assignments {
		if a.Session == "" {
			result.Instances[a.Instance] = a.ProfileID
		} else {
			result.Sessions = append(result.Sessions, Assignment{a.Instance, a.Session, a.ProfileID})
		}
	}
	slices.SortFunc(result.Sessions, func(a, b Assignment) int {
		if order := cmp.Compare(a.Instance, b.Instance); order != 0 {
			return order
		}
		return cmp.Compare(a.Session, b.Session)
	})
	return result
}

// Assign 设置实例缺省或单独会话的配置文件；profileID 为 nil 时取消指定。
func (s *Service) Assign(ctx context.Context, instance, session string, profileID *string) error {
	if !s.opt.Settings.Settings().HasInstance(instance) {
		return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "adapter instance not found"}
	}
	if session != "" {
		if err := validateSession(session, instance); err != nil {
			return err
		}
	}
	var id string
	if profileID != nil {
		if _, err := s.find(*profileID); err != nil {
			return err
		}
		id = *profileID
	}
	if err := s.opt.Store.AssignProfile(ctx, instance, session, id); err != nil {
		return err
	}
	return s.refreshAfterCommit(ctx)
}

// validateSession 校验会话格式和会话所属实例。
func validateSession(session, instance string) error {
	owner, _, _, _, err := message.ParseSID(session)
	if err != nil {
		return invalid(err.Error())
	}
	if owner != instance {
		return invalid("session does not match the instance")
	}
	return nil
}
