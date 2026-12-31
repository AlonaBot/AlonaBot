package github

import (
	"github.com/AlonaBot/AlonaBot/contracts/release"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

// CheckRepository 校验 GitHub 仓库来源的 owner/repo 格式。
func CheckRepository(source string) error {
	if !release.ValidRepository(source) {
		return problem.Invalid("source must be owner/repo")
	}
	return nil
}
