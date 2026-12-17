package adapterops

import (
	"strconv"
	"strings"
)

// actionOperationPrefix 隔开平台动作和普通插件操作，以便策略表按原有的操作键持久化。
const actionOperationPrefix = "adapter.action/"

// ActionOperation 将带平台前缀的动作名和声明版本编码为工具及策略共用的键。
// 调用方传入已核验的名称和非零版本。版本属于动作，不是组件协议版本；
// 同名动作更换参数契约后不能沿用另一版本的授权。
func ActionOperation(name string, version uint32) string {
	return actionOperationPrefix + name + "@" + strconv.FormatUint(uint64(version), 10)
}

// ActionOperationName 从规范策略键中取出带平台前缀的动作名。
// 格式不匹配、版本为零或含多余前导零时返回空串。返回值仅供匹配动作，
// 不能用它代替包含版本的完整键作授权判断。
func ActionOperationName(operation string) string {
	value, ok := strings.CutPrefix(operation, actionOperationPrefix)
	if !ok {
		return ""
	}
	name, version, ok := strings.Cut(value, "@")
	number, err := strconv.ParseUint(version, 10, 32)
	// 重新编码后必须逐字相同，防止多个键指向同一版本却命中不同策略。
	if !ok || err != nil || number == 0 || ActionOperation(name, uint32(number)) != operation {
		return ""
	}
	return name
}
