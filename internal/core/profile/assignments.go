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
	Session string `json:"session"`
	Profile string `json:"profile"`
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
			result.Sessions = append(result.Sessions, Assignment{a.Session, a.ProfileID})
		}
	}
	slices.SortFunc(result.Sessions, func(a, b Assignment) int {
		return cmp.Compare(a.Session, b.Session)
	})
	return result
}

// Assign 设置实例缺省或其会话的配置文件；非空 session 已由调用方绑定到 instance，profileID 为 nil 时取消指定。
func (s *Service) Assign(ctx context.Context, instance, session string, profileID *string) error {
	if !s.opt.Settings.Settings().HasInstance(instance) {
		return missingInstance(instance)
	}

	var id string
	if profileID != nil {
		if _, err := s.find(*profileID); err != nil {
			return err
		}
		id = *profileID
	}
	if err := s.opt.Store.Profile.Assign(ctx, instance, session, id); err != nil {
		return err
	}
	return s.refreshAfterCommit(ctx)
}

// missingInstance 报告会话或实例指派所引用的未配置实例。
func missingInstance(instance string) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "adapter instance not found: " + instance}
}
