package apply

import (
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// SecretAt 按秘密路径定位 JSON 值，同时返回还原后的路径。
// 数组下标单独占一段，~1 和 ~0 分别还原点号和波浪线。
func SecretAt(value any, path string) (any, []string, error) {
	parts := strings.Split(path, ".")
	for index, part := range parts {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "."), "~0", "~")
		parts[index] = part

		switch current := value.(type) {
		case map[string]any:
			value = current[part]
		case []any:
			index, err := strconv.Atoi(part)
			if err != nil || index < 0 || index >= len(current) {
				return nil, nil, problem.Invalid("invalid secret path")
			}
			value = current[index]
		default:
			return nil, nil, problem.Invalid("invalid secret path")
		}
	}
	return value, parts, nil
}

// DeclaresSecret 报告 Schema 是否把该位置声明为秘密；声明中的通配段匹配任意数组下标。
func DeclaresSecret(schema *configschema.Schema, parts []string) bool {
	for _, declared := range schema.SecretPaths() {
		if len(declared) != len(parts) {
			continue
		}
		match := true
		for index, part := range declared {
			if part != "*" && part != parts[index] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
