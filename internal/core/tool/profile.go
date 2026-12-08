package tool

import (
	"context"
	"errors"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/wire"
)

type policySnapshot struct {
	profiles *profile.Service
	id       string
}

// profileSnapshot 读取可信父调用选定的配置文件；无父调用时使用 default。
func (c *Catalog) profileSnapshot(ctx context.Context, in *wire.Inbound) (policySnapshot, error) {
	if c.resolve == nil {
		return policySnapshot{}, nil
	}
	var target *pb.Target
	profileID := "default"
	if in.ParentCallID != 0 {
		parent := in.ParentAttach.(*router.Invocation)
		profileID = parent.ProfileID
		target = parent.DefaultTarget
	}
	profiles, id, err := c.resolve(ctx, target)
	if profileID != "" {
		id = profileID
	}
	return policySnapshot{profiles: profiles, id: id}, err
}

// effective 从配置文件开关、配置文件覆盖、全局覆盖和声明缺省值依次取生效策略；读取失败时保留原始错误。
func (v policySnapshot) effective(pluginID, name string, operation bool, fallback pb.ToolPolicy, global func() (pb.ToolPolicy, error)) (pb.ToolPolicy, error) {
	// 1. 配置文件关闭组件时拒绝，开启时查找显式覆盖。
	if v.profiles != nil {
		policy, enabled, err := v.profiles.ToolPolicy(v.id, pluginID, name, operation)
		if err != nil {
			return pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED, err
		}
		if !enabled {
			return pb.ToolPolicy_TOOL_POLICY_DENY, nil
		}
		if policy != pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED {
			return policy, nil
		}
	}

	// 2. 全局覆盖继承时才采用声明的缺省值。
	policy, err := global()
	if errors.Is(err, database.ErrNotFound) || err == nil && policy == pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED {
		return fallback, nil
	}

	return policy, err
}
