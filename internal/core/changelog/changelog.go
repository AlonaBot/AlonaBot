// Package changelog 按请求语言读取 Core 和已安装组件的发行记录。
package changelog

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/component/catalog"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"github.com/AlonaBot/AlonaBot/internal/shared/concurrent"
	"golang.org/x/text/language"
)

//go:generate go run changelog_generate.go

var changelogHeading = regexp.MustCompile(`^## \[([^\]\r\n]+)\](?: - ([^\r\n]+))?[ \t]*$`)

// Entry 表示单个版本的发行记录条目。
type Entry struct {
	Version  string `json:"version"`
	Date     string `json:"date,omitempty"`
	Markdown string `json:"markdown"`
}

// Notes 表示按请求语言匹配后的发行记录集合。
type Notes struct {
	Locale  string  `json:"locale"`
	Entries []Entry `json:"entries"`
}

// Service 按请求语言读取 Core 和已安装组件的发行记录。
type Service struct {
	Catalog *catalog.Reader
	Locks   *concurrent.KeyedLock[string]
}

// Package 读取已安装程序包的发行记录，按请求语言选择条目。
func (s *Service) Package(ctx context.Context, id, acceptLanguage string) (Notes, error) {
	unlock := s.Locks.Lock(id)
	defer unlock()
	installed, err := s.Catalog.Records.GetInstall(ctx, id)
	if err != nil {
		return Notes{}, problem.Failure(err)
	}
	if installed.Uninstalled || installed.Source == component.DevelopmentSource {
		return Notes{}, problem.Failure(database.ErrNotFound)
	}
	root, err := os.OpenRoot(s.Catalog.Directory(installed))
	if err != nil {
		return Notes{}, problem.Failure(err)
	}
	result, err := readChangelog(root.FS(), acceptLanguage)
	return result, problem.Failure(errors.Join(err, root.Close()))
}

// Core 从内置发行记录中返回所选语言的 Core 变更条目。
func (s *Service) Core(acceptLanguage string) Notes {
	tags, _, _ := language.ParseAcceptLanguage(acceptLanguage)
	locale := matchLocale([]string{manifest.ChangelogLocale, "zh-CN"}, tags)
	return Notes{Locale: locale, Entries: splitChangelog(coreChangelogMarkdown[locale])}
}

// readChangelog 从程序包根读取可用的发行记录，缺少记录时返回空列表。
func readChangelog(root fs.FS, acceptLanguage string) (Notes, error) {
	result := Notes{Locale: manifest.ChangelogLocale, Entries: []Entry{}}
	raw, err := fs.ReadFile(root, manifest.ChangelogFile)
	if err == nil {
		result.Entries = splitChangelog(string(raw))
		return result, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return result, err
	}
	versions, err := fs.ReadDir(root, manifest.ChangelogDirectory)
	if errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}

	// 1. 先确定版本顺序，响应语言取最新版本实际采用的语言。
	slices.SortStableFunc(versions, func(a, b fs.DirEntry) int { return -manifest.CompareChangelogVersions(a.Name(), b.Name()) })
	tags, _, _ := language.ParseAcceptLanguage(acceptLanguage)
	for _, version := range versions {
		dir := manifest.ChangelogDirectory + "/" + version.Name()
		files, err := fs.ReadDir(root, dir)
		if err != nil {
			return result, err
		}
		locales := make([]string, 0, len(files))
		for _, file := range files {
			locales = append(locales, strings.TrimSuffix(file.Name(), manifest.ChangelogExtension))
		}
		locale := matchLocale(locales, tags)
		raw, err := fs.ReadFile(root, dir+"/"+locale+manifest.ChangelogExtension)
		if err != nil {
			return result, err
		}
		if len(result.Entries) == 0 {
			result.Locale = locale
		}
		result.Entries = append(result.Entries, Entry{Version: version.Name(), Markdown: string(raw)})
	}
	return result, nil
}

// matchLocale 优先匹配请求的完整语言标签或同语种版本，否则选缺省语言。
func matchLocale(locales []string, tags []language.Tag) string {
	for _, tag := range tags {
		locale := tag.String()
		if slices.Contains(locales, locale) {
			return locale
		}
		for _, available := range locales {
			normalized, err := language.Parse(available)
			if err == nil && normalized == tag {
				return available
			}
		}
		base, _, _ := strings.Cut(locale, "-")
		for _, available := range locales {
			primary, _, _ := strings.Cut(language.Make(available).String(), "-")
			if primary == base {
				return available
			}
		}
	}
	return manifest.ChangelogLocale
}

// splitChangelog 按围栏代码块之外的版本标题切分 Markdown，保留原文空白。
func splitChangelog(markdown string) []Entry {
	entries := []Entry{}
	var current *Entry
	start, offset := 0, 0
	fence := ""

	// 1. 扫描围栏代码块以外的版本标题，按原文偏移量切分，保留正文中的换行和空白。
	for _, line := range strings.SplitAfter(markdown, "\n") {
		text := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		trimmed := strings.TrimLeft(text, " ")
		if len(text)-len(trimmed) <= 3 && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			char := trimmed[0]
			count := len(trimmed) - len(strings.TrimLeft(trimmed, string(char)))
			if fence == "" {
				if char != '`' || !strings.Contains(trimmed[count:], "`") {
					fence = trimmed[:count]
				}
			} else if char == fence[0] && count >= len(fence) && strings.TrimSpace(trimmed[count:]) == "" {
				fence = ""
			}
			offset += len(line)
			continue
		}
		if fence != "" {
			offset += len(line)
			continue
		}

		heading := changelogHeading.FindStringSubmatch(text)
		if heading != nil && (heading[1] == "Unreleased" || manifest.ValidVersion(heading[1])) {
			if current != nil {
				current.Markdown = markdown[start:offset]
				entries = append(entries, *current)
			}
			current = nil
			if heading[1] != "Unreleased" {
				current = &Entry{Version: heading[1], Date: strings.TrimSpace(heading[2])}
			}
			start = offset + len(line)
		}
		offset += len(line)
	}

	// 2. 收集最后一条版本记录；末尾没有下一个标题触发切分。
	if current != nil {
		current.Markdown = markdown[start:]
		entries = append(entries, *current)
	}

	// 3. 按版本倒序返回记录，同版本保持原来的顺序。
	slices.SortStableFunc(entries, func(a, b Entry) int { return -manifest.CompareChangelogVersions(a.Version, b.Version) })
	return entries
}
