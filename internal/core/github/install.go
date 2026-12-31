package github

import (
	"regexp"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/core/problem"
)

var repositoryName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

var repositoryAddress = regexp.MustCompile(`(?i)^(?:(?:https?|git\+https)://(?:www\.)?github\.com/|(?:www\.)?github\.com/|ssh://git@github\.com/|git@github\.com:)([^?#]+?)(?:\.git)?/*(?:[?#].*)?$`)

// InstallRepository 将插件提交的 GitHub 仓库地址转换为安装服务使用的 owner/repo。
func InstallRepository(source string) (string, error) {
	source = strings.TrimSpace(source)
	if match := repositoryAddress.FindStringSubmatch(source); match != nil {
		source = match[1]
	}
	if err := CheckRepository(source); err != nil {
		return "", err
	}
	return source, nil
}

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
