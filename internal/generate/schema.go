package generate

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
)

const configSchemaFileName = "plugin_config_schema.json"

// configSchema 读取组件配置 Schema 并收集声明诊断。
func (s *scan) configSchema() error {
	// 1. 未声明 schema 时使用空字段集核对翻译，生成项保持 nil。
	fileName := configSchemaFileName
	if s.adapterProject {
		fileName = instanceSchemaFileName
	}
	raw, err := s.resourceFile(fileName)
	present := err == nil
	if errors.Is(err, os.ErrNotExist) {
		raw = []byte(`{}`)
	} else if err != nil {
		return fmt.Errorf("read config schema: %w", err)
	}
	schema, problems := configschema.Parse(raw)
	s.schemaProblems(fileName, problems)
	if len(problems) != 0 {
		return nil
	}
	if present && !s.adapterProject {
		s.result.ConfigSchema = schema.Canonical()
	}

	// 2. 复用已读原文核对 config 字段与模板；JSON 解析问题由 readI18n 报告。
	for _, file := range slices.Sorted(maps.Keys(s.i18nFiles)) {
		relative := filepath.ToSlash(filepath.Join(i18nDirectory, file))
		var translation struct {
			Config json.RawMessage `json:"config"`
		}
		if err := json.Unmarshal(s.i18nFiles[file], &translation); err != nil {
			continue
		}
		s.schemaProblems(relative, schema.CheckI18n(translation.Config))
	}
	return nil
}

// schemaProblems 将 Schema 校验问题转成带文件位置的生成诊断。
func (s *scan) schemaProblems(file string, problems []configschema.Problem) {
	for _, problem := range problems {
		s.result.Diagnostics = append(s.result.Diagnostics, Diagnostic{file + ":" + problem.Path, problem.Message})
	}
}
