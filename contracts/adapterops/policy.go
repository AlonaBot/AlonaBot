package adapterops

import (
	"strconv"
	"strings"
)

// actionOperationPrefix 给平台动作加上前缀，避免和普通插件操作使用同一个策略键。
const actionOperationPrefix = "adapter.action/"

// ActionOperation 把动作名和版本拼成策略键，例如 adapter.action/demo.mute@1。
// 调用方要先校验动作名和版本。这里使用动作本身的版本，不是组件协议版本。
// 不同版本有不同的键，不会共用授权。
func ActionOperation(name string, version uint32) string {
	return actionOperationPrefix + name + "@" + strconv.FormatUint(uint64(version), 10)
}

// ActionOperationName 从策略键中取出带平台前缀的动作名。
// 例如 adapter.action/demo.mute@1 返回 demo.mute。
// 格式不对、版本为零，或者写成 @01 时，返回空字符串。
// 判断授权仍须使用包含版本的完整键。
func ActionOperationName(operation string) string {
	value, ok := strings.CutPrefix(operation, actionOperationPrefix)
	if !ok {
		return ""
	}
	name, version, ok := strings.Cut(value, "@")
	number, err := strconv.ParseUint(version, 10, 32)
	// 策略键只能有一种写法。例如 @01 虽然能解析为 1，也不能当成 @1 使用。
	if !ok || err != nil || number == 0 || ActionOperation(name, uint32(number)) != operation {
		return ""
	}
	return name
}
