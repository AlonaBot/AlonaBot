package manifest

import "strings"

const (
	// ChangelogFile 指定单文件变更日志路径。
	ChangelogFile = "CHANGELOG.md"
	// ChangelogDirectory 指定按版本组织的变更日志目录。
	ChangelogDirectory = "changelog"
	// ChangelogLocale 指定变更日志必须包含的源语言。
	ChangelogLocale = "en-US"
	// ChangelogExtension 指定语言文件的 Markdown 扩展名。
	ChangelogExtension = ".md"
)

// CompareChangelogVersions 按 SemVer 优先级比较已安装包中的版本目录名。
func CompareChangelogVersions(a, b string) int {
	return compareVersionParts(changelogVersionParts(a), changelogVersionParts(b))
}

// changelogVersionParts 提取变更日志路径中的版本段并忽略构建元数据。
func changelogVersionParts(version string) []string {
	version, _, _ = strings.Cut(version, "+")
	base, pre, _ := strings.Cut(version, "-")
	return append(append([]string{""}, strings.Split(base, ".")...), pre)
}
