// Package configenv 展开 JSON 配置值中的完整环境变量引用。
package configenv

import (
	"os"
	"regexp"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
)

var reference = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*\}$`)

// ExpandString 展开形如 ${NAME} 的完整引用，保留普通字符串和显式设置的空环境变量。
func ExpandString(value string) (string, error) {
	if !reference.MatchString(value) {
		return value, nil
	}
	name := value[2 : len(value)-1]
	expanded, exists := os.LookupEnv(name)
	if !exists {
		return "", &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: "environment variable " + name + " is not set"}
	}
	return expanded, nil
}

// Expand 展开 JSON 对象和数组中作为值的完整引用，保留原配置。变量缺失时返回错误。
func Expand(value any) (any, error) {
	switch value := value.(type) {
	case string:
		return ExpandString(value)
	case map[string]any:
		result := make(map[string]any, len(value))
		for key, child := range value {
			expanded, err := Expand(child)
			if err != nil {
				return nil, err
			}
			result[key] = expanded
		}
		return result, nil
	case []any:
		result := make([]any, len(value))
		for index, child := range value {
			expanded, err := Expand(child)
			if err != nil {
				return nil, err
			}
			result[index] = expanded
		}
		return result, nil
	}
	return value, nil
}
