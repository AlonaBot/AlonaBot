package github

import (
	"regexp"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

var repositoryName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// CheckRepository 校验 GitHub 仓库来源的 owner/repo 格式。
func CheckRepository(source string) error {
	if !repositoryName.MatchString(source) {
		return problem.Invalid("source must be owner/repo")
	}
	for _, part := range strings.Split(source, "/") {
		if part == "." || part == ".." {
			return problem.Invalid("source must be owner/repo")
		}
	}
	return nil
}
