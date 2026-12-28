package generate

import (
	"errors"
	"fmt"
	"os"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

const configSchemaFileName = componentresources.PluginSchemaFile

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

	// 2. 与普通启动共用字段和模板翻译检查。
	for _, problem := range componentresources.CheckConfigTranslations(schema, s.i18nFiles) {
		s.result.Diagnostics = append(s.result.Diagnostics, Diagnostic{problem.Path, problem.Message})
	}
	return nil
}

// schemaProblems 将 Schema 校验问题转成带文件位置的生成诊断。
func (s *scan) schemaProblems(file string, problems []configschema.Problem) {
	for _, problem := range problems {
		s.result.Diagnostics = append(s.result.Diagnostics, Diagnostic{file + ":" + problem.Path, problem.Message})
	}
}
