package release

import (
	_ "embed"
	"regexp"
	"strings"
)

// repositoryPattern 与插件市场的收录脚本共用，第一组捕获 owner/repo。
//
//go:embed repository.txt
var repositoryPattern string

var repositoryAddress = regexp.MustCompile("(?i)" + strings.TrimSpace(repositoryPattern))
var repositoryName = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)

// ValidRepository 校验索引和下载路径中已规范化的 owner/repo。
func ValidRepository(repo string) bool {
	owner, name, _ := strings.Cut(repo, "/")
	return repositoryName.MatchString(repo) && owner != "." && owner != ".." && name != "." && name != ".."
}

// ParseRepository 从 GitHub 仓库地址或简写中提取 owner/repo，保留名称大小写。
func ParseRepository(source string) (string, bool) {
	match := repositoryAddress.FindStringSubmatch(strings.TrimSpace(source))
	if match == nil || !ValidRepository(match[1]) {
		return "", false
	}
	return match[1], true
}
