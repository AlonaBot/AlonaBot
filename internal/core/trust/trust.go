// Package trust 定义官方组件的仓库来源与预装组件。
//
// 官方组件清单维护在同目录的 official.yaml，预装组件清单维护在 preinstall.yaml，
// 两者都在构建时嵌入二进制；预装组件必须是官方组件。
package trust

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

//go:embed official.yaml
var officialYAML []byte

//go:embed preinstall.yaml
var preinstallYAML []byte

// official 是组件 ID 到规范来源的映射，包初始化时由 official.yaml 生成。
var official = mustParse(officialYAML)

// preinstalled 按 preinstall.yaml 的顺序列出预装组件 ID。
var preinstalled = mustParsePreinstall(preinstallYAML, official)

// mustParse 解析内嵌官方组件与来源的映射，清单无效时终止初始化。
func mustParse(raw []byte) map[string]string {
	var entries []struct {
		ID     string `yaml:"id"`
		Source string `yaml:"source"`
	}
	if err := yaml.Unmarshal(raw, &entries); err != nil {
		panic(fmt.Sprintf("trust: parse official.yaml: %v", err))
	}
	sources := make(map[string]string, len(entries))
	for _, entry := range entries {
		if entry.ID == "" || entry.Source == "" {
			panic(fmt.Sprintf("trust: official.yaml entry %q has an empty id or source", entry.ID))
		}
		if _, ok := sources[entry.ID]; ok {
			panic(fmt.Sprintf("trust: official.yaml lists %q twice", entry.ID))
		}
		sources[entry.ID] = entry.Source
	}
	return sources
}

// mustParsePreinstall 解析内嵌预装组件顺序，清单无效时终止初始化。
func mustParsePreinstall(raw []byte, official map[string]string) []string {
	var entries []struct {
		ID string `yaml:"id"`
	}
	if err := yaml.Unmarshal(raw, &entries); err != nil {
		panic(fmt.Sprintf("trust: parse preinstall.yaml: %v", err))
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if _, ok := official[entry.ID]; !ok {
			panic(fmt.Sprintf("trust: preinstall.yaml lists %q, which is not in official.yaml", entry.ID))
		}
		if slices.Contains(ids, entry.ID) {
			panic(fmt.Sprintf("trust: preinstall.yaml lists %q twice", entry.ID))
		}
		ids = append(ids, entry.ID)
	}
	return ids
}

// Preinstalled 按清单顺序返回预装组件 ID；整合发行收录这些组件，Core 首次启动时安装并启用。
func Preinstalled() []string {
	return slices.Clone(preinstalled)
}

// Source 返回官方组件独立仓库的规范来源；未知组件返回空字符串。
func Source(id string) string {
	return official[id]
}

// MatchesSource 同时绑定组件身份与确切仓库来源。
func MatchesSource(id, source string) bool {
	expected := Source(id)
	return expected != "" && strings.TrimPrefix(source, "https://") == expected
}
