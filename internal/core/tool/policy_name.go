package tool

import (
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
)

// PolicyName 将工具策略覆盖转换为管理 API 名称，未覆盖时返回 inherit。
func PolicyName(value pb.ToolPolicy) string {
	switch value {
	case pb.ToolPolicy_TOOL_POLICY_ALLOW:
		return "allow"
	case pb.ToolPolicy_TOOL_POLICY_CONFIRM:
		return "confirm"
	case pb.ToolPolicy_TOOL_POLICY_DENY:
		return "deny"
	default:
		return "inherit"
	}
}
