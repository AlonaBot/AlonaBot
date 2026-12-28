package apply

import (
	"strconv"
)

// PreserveInstanceSecret 按非空 secret 路径将省略的旧字段回填到 value。
// 原地更新匹配的对象，保留显式提交的值和数组长度。
func PreserveInstanceSecret(value, original any, path []string) {
	if array, ok := value.([]any); ok && path[0] == "*" {
		prior, _ := original.([]any)
		for index, child := range array {
			if index < len(prior) {
				PreserveInstanceSecret(child, prior[index], path[1:])
			}
		}
		return
	}
	current, ok := value.(map[string]any)
	prior, wasObject := original.(map[string]any)
	if !ok || !wasObject {
		return
	}
	key := path[0]
	old, present := prior[key]
	if !present {
		return
	}
	next, present := current[key]
	if !present {
		current[key] = old
		return
	}
	if len(path) > 1 {
		PreserveInstanceSecret(next, old, path[1:])
	}
}

// RedactSecretPath 将匹配路径的值替换为公开的 secret 状态，保留其余字段。
func RedactSecretPath(value any, path []string) {
	if len(path) == 0 {
		return
	}

	if array, ok := value.([]any); ok {
		for index, child := range array {
			if path[0] == "*" || path[0] == strconv.Itoa(index) {
				if len(path) == 1 {
					array[index] = SecretState(child)
				} else {
					RedactSecretPath(child, path[1:])
				}
			}
		}
		return
	}

	object, ok := value.(map[string]any)
	if !ok {
		return
	}
	// Pending 中的单个对象会在校正时转成列表，应用前也要遮盖元素内的秘密。
	if path[0] == "*" {
		RedactSecretPath(object, path[1:])
		return
	}
	child, found := object[path[0]]
	if !found {
		return
	}

	if len(path) == 1 {
		object[path[0]] = SecretState(child)
		return
	}
	RedactSecretPath(child, path[1:])
}

// SecretState 将实例秘密值投影为设置状态标记，保留已有标记的布尔值。
func SecretState(value any) map[string]bool {
	if set, masked := secretMask(value); masked {
		return map[string]bool{"$secret_set": set}
	}
	return map[string]bool{"$secret_set": value != "" && value != nil}
}
