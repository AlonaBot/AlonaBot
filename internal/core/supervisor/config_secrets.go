package supervisor

import (
	"encoding/json"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
)

type secretPathField struct {
	Type      configschema.FieldType
	Items     map[string]secretPathField
	Templates map[string]struct{ Items map[string]secretPathField }
}

// correctedSecretPaths 将历史路径对齐到校正后的声明结构；未知字段的剩余路径保持原样。
func correctedSecretPaths(schema []byte, paths []string) ([]string, error) {
	if len(schema) == 0 {
		return paths, nil
	}
	var fields map[string]secretPathField
	if err := json.Unmarshal(schema, &fields); err != nil {
		return nil, err
	}
	mapped := make([]string, 0, len(paths))
	for _, path := range paths {
		mapped = append(mapped, strings.Join(correctedSecretFields(fields, strings.Split(path, ".")), "."))
	}
	return mapped, nil
}

// correctedSecretFields 以当前对象字段声明递归确定校正后秘密路径。
func correctedSecretFields(fields map[string]secretPathField, path []string) []string {
	if len(path) == 0 {
		return nil
	}
	return append([]string{path[0]}, correctedSecretField(fields[path[0]], path[1:])...)
}

// correctedSecretField 按对象、列表或模板的校正方式重建秘密路径。
func correctedSecretField(field secretPathField, path []string) []string {
	switch field.Type {
	case configschema.TypeObject:
		return correctedSecretFields(field.Items, path)
	case configschema.TypeList, configschema.TypeTemplateList:
		// list 校正把单元素输入包成数组；既有数组模式只消费一次通配符。
		if len(path) > 0 && path[0] == "*" {
			path = path[1:]
		}
		if field.Type == configschema.TypeList {
			return append([]string{"*"}, correctedSecretFields(field.Items, path)...)
		}
		field.Type = configschema.TypeTemplate
		return append([]string{"*"}, correctedSecretField(field, path)...)
	case configschema.TypeTemplate:
		if len(path) == 0 {
			return nil
		}
		return append([]string{path[0]}, correctedSecretFields(field.Templates[path[0]].Items, path[1:])...)
	default:
		return path
	}
}
