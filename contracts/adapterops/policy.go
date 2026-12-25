package adapterops

import "strings"

// actionOperationPrefix 给平台动作加上前缀，避免和普通插件操作使用同一个策略键。
const actionOperationPrefix = "adapter.action/"

// ActionOperation 为已校验的限定动作名生成策略键，同名动作的所有版本共用该键。
func ActionOperation(name string) string {
	return actionOperationPrefix + name
}

// ActionOperationName 去掉策略键前缀，缺少前缀时返回空字符串。调用方负责校验限定动作名。
func ActionOperationName(operation string) string {
	name, ok := strings.CutPrefix(operation, actionOperationPrefix)
	if !ok {
		return ""
	}
	return name
}
