package manifest

import (
	"cmp"
	"fmt"
	"strings"
)

// AdapterDependency 声明所依赖的平台类型、extension 与动作版本。
type AdapterDependency struct {
	AdapterID  string                 `yaml:"adapter_id"`
	Extensions []ExtensionRequirement `yaml:"extensions"`
	Actions    []ActionRequirement    `yaml:"actions"`
	Required   bool                   `yaml:"required"` // false 表示可选依赖
}

// ExtensionRequirement 指定一个 extension 的名称与精确版本。
type ExtensionRequirement struct {
	Name    string `yaml:"name"`
	Version uint32 `yaml:"version"`
}

// ActionRequirement 指定平台动作的完整名称与精确版本。
type ActionRequirement struct {
	Name    string `yaml:"name"`
	Version uint32 `yaml:"version"`
}

// PluginDependency 声明所依赖的插件与最低版本。
type PluginDependency struct {
	PluginID   string `yaml:"plugin_id"`
	MinVersion string `yaml:"min_version"` // 空串表示不限版本
	Required   bool   `yaml:"required"`
}

// Installed 提供依赖检查所需的安装与启用快照。
type Installed struct {
	Plugins  map[string]string                 // 只含已启用插件的 ID 与版本
	Adapters map[string][]ExtensionRequirement // Deprecated: 适配器建议不参与依赖检查。
	Actions  map[string][]ActionRequirement    // Deprecated: 动作按调用检查。
}

// Problem 报告一项依赖缺失或版本不足。
type Problem struct {
	Dependency string
	Required   bool // 调用方据此拒绝启用或仅记录诊断
	Reason     string
}

// validateDependencies 检查插件依赖声明，返回首个格式错误或冲突。
func (m *Manifest) validateDependencies() error {
	plugins := make(map[string]bool)
	for _, dependency := range m.PluginDependencies {
		if _, err := componentID(dependency.PluginID, RolePlugin); err != nil {
			return fmt.Errorf("plugin_dependencies: %w", err)
		}
		if plugins[dependency.PluginID] {
			return fmt.Errorf("duplicate plugin dependency %q", dependency.PluginID)
		}
		plugins[dependency.PluginID] = true
		if dependency.MinVersion != "" && !ValidVersion(dependency.MinVersion) {
			return fmt.Errorf("plugin dependency %q min_version %q is not valid SemVer", dependency.PluginID, dependency.MinVersion)
		}
		if dependency.Required && dependency.PluginID == m.ID {
			return fmt.Errorf("required plugin dependency %q refers to itself", dependency.PluginID)
		}
	}
	return nil
}

// CheckDependencies 根据已校验的 manifest 与安装快照报告全部依赖问题，不修改启用状态。
// 插件版本使用 SemVer 比较；可选依赖的问题同样返回，由调用方记录诊断。
func CheckDependencies(m *Manifest, in Installed) []Problem {
	var problems []Problem

	for _, dependency := range m.PluginDependencies {
		version, enabled := in.Plugins[dependency.PluginID]
		if !enabled {
			problems = append(problems, Problem{dependency.PluginID, dependency.Required, "plugin is not installed or enabled"})
		} else if dependency.MinVersion != "" && CompareVersions(version, dependency.MinVersion) < 0 {
			problems = append(problems, Problem{dependency.PluginID, dependency.Required, fmt.Sprintf("version %q is lower than min_version %q", version, dependency.MinVersion)})
		}
	}
	return problems
}

// CompareVersions 比较两个已验证的 SemVer 版本，忽略构建元数据。
func CompareVersions(a, b string) int {
	return compareVersionParts(semver.FindStringSubmatch(a), semver.FindStringSubmatch(b))
}

// compareVersionParts 按主版本、次版本、修订号及预发布标识符排序。
func compareVersionParts(left, right []string) int {
	// 1. 先按数值比较主版本、次版本与修订版本。
	for i := 1; i <= 3; i++ {
		if order := compareNumericIdentifier(left[i], right[i]); order != 0 {
			return order
		}
	}

	// 2. 正式版本高于预发布版本；build metadata 不参与版本排序。
	if left[4] == right[4] {
		return 0
	}
	if left[4] == "" {
		return 1
	}
	if right[4] == "" {
		return -1
	}

	// 3. 逐个比较预发布标识符，数字标识符低于文本标识符。
	leftParts, rightParts := strings.Split(left[4], "."), strings.Split(right[4], ".")
	for i := range min(len(leftParts), len(rightParts)) {
		l, r := leftParts[i], rightParts[i]
		leftNumeric, rightNumeric := strings.Trim(l, "0123456789") == "", strings.Trim(r, "0123456789") == ""
		var order int
		switch {
		case leftNumeric && rightNumeric:
			order = compareNumericIdentifier(l, r)
		case leftNumeric:
			order = -1
		case rightNumeric:
			order = 1
		default:
			order = strings.Compare(l, r)
		}
		if order != 0 {
			return order
		}
	}
	return cmp.Compare(len(leftParts), len(rightParts))
}

// compareNumericIdentifier 先比较无前导零的数字位数，避免大版本号溢出。
func compareNumericIdentifier(a, b string) int {
	if order := cmp.Compare(len(a), len(b)); order != 0 {
		return order
	}
	return strings.Compare(a, b)
}
