package generate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

const instanceSchemaFileName = componentresources.AdapterSchemaFile

// instanceSchema 读取并校验 Adapter 的实例配置 Schema。
func (s *scan) instanceSchema() (bool, error) {
	raw, err := s.resourceFile(instanceSchemaFileName)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read adapter_config_schema.json: %w", err)
	}
	schema, problems := configschema.Parse(raw)
	if len(problems) == 0 {
		s.instanceJSON = schema.Canonical()
	}
	s.schemaProblems(instanceSchemaFileName, problems)
	return true, nil
}

// hasBuildSource 让只有实例声明的目录直接完成检查；有源码时仍由 Go 工具链选择文件。
func (s *scan) hasBuildSource() (bool, error) {
	goSource := func(name string) bool {
		return strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
	}
	for path, replacement := range s.overlay {
		if replacement != "" && filepath.Dir(path) == s.dir && goSource(path) {
			return true, nil
		}
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return false, fmt.Errorf("read instance schema directory: %w", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && goSource(name) {
			if _, replaced := s.overlay[filepath.Join(s.dir, name)]; !replaced {
				return true, nil
			}
		}
	}
	return false, nil
}
