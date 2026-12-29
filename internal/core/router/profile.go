package router

import (
	"context"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/profile"
)

// Profile 从装配的快照入口读取配置文件；无默认目标时始终使用 default。
func (r *Router) Profile(ctx context.Context, pluginID string, target *pb.Target) (string, bool, error) {
	return r.profiles.Resolve(ctx, pluginID, target)
}

// PresetForProfile 查询指定配置文件为目标组件绑定的配置方案 ID；默认方案返回空串。
func (r *Router) PresetForProfile(ctx context.Context, pluginID, profileID string) string {
	presetID, err := r.profiles.PresetForProfile(ctx, pluginID, profileID)
	if err != nil {
		return ""
	}
	return presetID
}

// CheckAgentAccess 在会话服务调用和消息投递时复核 Agent 开关。无会话的管理调用不受影响。
func (r *Router) CheckAgentAccess(ctx context.Context, pluginID string, target *pb.Target) *pb.ErrorInfo {
	if target.GetChatId() == "" || r.agent == nil {
		return nil
	}
	agent, err := r.agent(ctx)
	if err != nil {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
	}
	if pluginID != agent {
		return nil
	}
	enabled, err := r.profiles.Store.Profile.SessionPluginEnabled(ctx, target.GetAdapterInstanceId(), profile.TargetSession(target), profile.Default, pluginID)
	if err != nil {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_INTERNAL, SafeMessage: err.Error()}
	}
	if !enabled {
		return &pb.ErrorInfo{Code: pb.ErrorCode_ERROR_CODE_PERMISSION_DENIED, SafeMessage: "agent is disabled for this profile"}
	}
	return nil
}

// encodedProfile 将默认配置文件 ID 编码为空串，保留自定义 ID。
func encodedProfile(id string) string {
	if id == profile.Default {
		return ""
	}
	return id
}
