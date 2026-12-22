package manifest

import (
	"fmt"
	"strings"

	ranges "github.com/Masterminds/semver/v3"
	"go.yaml.in/yaml/v3"
)

// AdapterHint 描述一个平台及可选的仓库版本建议。
type AdapterHint struct {
	AdapterID string
	Source    string
	Version   string
}

// UnmarshalYAML 解析平台简写和单平台来源声明。
func (h *AdapterHint) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!str" {
		h.AdapterID = n.Value
		return CheckAdapterID(h.AdapterID)
	}
	if n.Kind != yaml.MappingNode || len(n.Content) != 2 || n.Content[1].Kind != yaml.MappingNode {
		return fmt.Errorf("invalid adapter declaration at line %d", n.Line)
	}
	if n.Content[0].ShortTag() != "!!str" {
		return fmt.Errorf("expected adapter ID at line %d", n.Line)
	}
	h.AdapterID = n.Content[0].Value
	if err := CheckAdapterID(h.AdapterID); err != nil {
		return err
	}
	var fields map[string]string
	if err := n.Content[1].Decode(&fields); err != nil {
		return err
	}
	h.Source, h.Version = fields["source"], fields["version"]
	if len(fields) != 2 || strings.TrimSpace(h.Source) == "" || h.Version == "" {
		return fmt.Errorf("adapter %s requires only source and version at line %d", h.AdapterID, n.Line)
	}
	if _, err := ranges.NewConstraint(h.Version); err != nil {
		return fmt.Errorf("adapter %s version at line %d: %w", h.AdapterID, n.Line, err)
	}
	return nil
}

// MarshalYAML 保持工程和包内清单的声明格式一致。
func (h AdapterHint) MarshalYAML() (any, error) {
	if h.Source == "" {
		return h.AdapterID, nil
	}
	return map[string]map[string]string{h.AdapterID: {"source": h.Source, "version": h.Version}}, nil
}

// Matches 判断已验证的来源版本是否在推荐范围内。
func (h AdapterHint) Matches(version string) (bool, error) {
	c, err := ranges.NewConstraint(h.Version)
	if err != nil {
		return false, err
	}
	v, err := ranges.StrictNewVersion(version)
	if err != nil {
		return false, err
	}
	return c.Check(v), nil
}

// normalizePlatforms 将用户别名转换为发行目标名。
func (m *Manifest) normalizePlatforms() error {
	for i, target := range m.Platforms {
		os, arch, exact := strings.Cut(target, "/")
		if os == "macos" {
			os = "darwin"
		}
		switch arch {
		case "x64", "x86_64":
			arch = "amd64"
		case "aarch64":
			arch = "arm64"
		}
		valid := false
		for _, p := range Platforms {
			if os == p.OS && (!exact || arch == p.Arch) {
				valid = true
				break
			}
		}
		if !valid {
			return fmt.Errorf("unsupported platform %q", target)
		}
		m.Platforms[i] = os
		if exact {
			m.Platforms[i] += "/" + arch
		}
	}
	return nil
}

// CheckPlatform 检查目标是否在作者声明的运行范围内。
func (m *Manifest) CheckPlatform(os, arch string) error {
	if len(m.Platforms) == 0 {
		return nil
	}
	for _, p := range m.Platforms {
		if p == os || p == os+"/"+arch {
			return nil
		}
	}
	return fmt.Errorf("platform %s/%s is outside declared platforms %v", os, arch, m.Platforms)
}
