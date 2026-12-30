package tool

import (
	"context"
	"errors"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
	"github.com/AlonaBot/AlonaBot/internal/core/router"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
)

type profilePolicy struct {
	profiles *profile.Service
	id       string
}

// resolveProfilePolicy 读取可信父调用选定的配置文件；无父调用时使用 default。
func (c *Catalog) resolveProfilePolicy(ctx context.Context, in *wire.Inbound) (profilePolicy, error) {
	var target *pb.Target
	profileID := "default"
	if in.ParentCallID != 0 {
		parent, _ := router.ParentInvocation(in)
		profileID = parent.ProfileID
		target = parent.DefaultTarget
	}
	profiles, id, err := c.profiles.ToolProfile(ctx, target)
	if profileID != "" {
		id = profileID
	}
	return profilePolicy{profiles: profiles, id: id}, err
}

// effective 从配置文件开关、配置文件覆盖、全局覆盖和声明缺省值依次取生效策略；读取失败时保留原始错误。
func (v profilePolicy) effective(pluginID, name string, operation bool, fallback pb.ToolPolicy, global func() (pb.ToolPolicy, error)) (pb.ToolPolicy, error) {
	// 1. 配置文件关闭组件时拒绝，开启时查找显式覆盖。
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

	// 2. 全局覆盖继承时才采用声明的缺省值。
	policy, err = global()
	if errors.Is(err, database.ErrNotFound) || err == nil && policy == pb.ToolPolicy_TOOL_POLICY_UNSPECIFIED {
		return fallback, nil
	}

	return policy, err
}

// checkAfterConfirmation 仅让等待期间新生效的拒绝收紧原授权，保留父调用选定的配置文件。
func (c *Catalog) checkAfterConfirmation(ctx context.Context, in *wire.Inbound, pluginID, name string, operation bool, global pb.ToolPolicy) *pb.ErrorInfo {
	view, err := c.resolveProfilePolicy(ctx, in)
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "refresh profile policies: "+err.Error()).Err
	}
	policy, err := view.effective(pluginID, name, operation, pb.ToolPolicy_TOOL_POLICY_CONFIRM, func() (pb.ToolPolicy, error) { return global, nil })
	if err != nil {
		return failure(pb.ErrorCode_ERROR_CODE_INTERNAL, "refresh tool policy: "+err.Error()).Err
	}
	if policy == pb.ToolPolicy_TOOL_POLICY_DENY {
		return failure(pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, "tool policy changed during confirmation").Err
	}
	return nil
}
