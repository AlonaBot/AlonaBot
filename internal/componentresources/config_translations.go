package componentresources

import (
	"encoding/json"
	"maps"
	"path"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
)

// CheckConfigTranslations 核对翻译目录中的 config 与配置声明，问题路径包含翻译文件名。
// schema 为 nil 时按空字段集检查，目录的 JSON 结构由 i18n 校验。
func CheckConfigTranslations(schema *configschema.Schema, files map[string][]byte) []configschema.Problem {
	if schema == nil {
		schema = new(configschema.Schema)
	}
	var problems []configschema.Problem
	for _, file := range slices.Sorted(maps.Keys(files)) {
		var translation struct {
			Config json.RawMessage `json:"config"`
		}
		if err := json.Unmarshal(files[file], &translation); err != nil {
			continue // 翻译目录的结构校验负责报告解析错误。
		}
		for _, problem := range schema.CheckI18n(translation.Config) {
			problem.Path = path.Join(I18nDirectory, file) + ":" + problem.Path
			problems = append(problems, problem)
		}
	}
	return problems
}
