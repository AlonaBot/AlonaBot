package manage

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/core/state/database"
	"golang.org/x/text/language"
)

//go:generate go run changelog_generate.go

var changelogHeading = regexp.MustCompile(`^## \[([^\]\r\n]+)\](?: - ([^\r\n]+))?[ \t]*$`)

type changelogEntry struct {
	Version  string `json:"version"`
	Date     string `json:"date,omitempty"`
	Markdown string `json:"markdown"`
}

type changelogResponse struct {
	Locale  string           `json:"locale"`
	Entries []changelogEntry `json:"entries"`
}

// packageChangelog 读取已安装程序包的发行记录，按请求语言选择条目。
func (s *Service) packageChangelog(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	unlock := s.lock(id)
	defer unlock()
	installed, err := s.opt.Store.Component.GetInstall(r.Context(), id)
	if err != nil {
		respond(w, nil, failure(err))
		return
	}
	if installed.Uninstalled || installed.Source == component.DevelopmentSource {
		respond(w, nil, failure(database.ErrNotFound))
		return
	}
	root, err := os.OpenRoot(s.directory(installed))
	if err != nil {
		respond(w, nil, failure(err))
		return
	}
	defer root.Close()
	result, err := readChangelog(root.FS(), r.Header.Get("Accept-Language"))
	respond(w, result, failure(err))
}

// coreChangelog 从内置发行记录中返回所选语言的 Core 变更条目。
func (s *Service) coreChangelog(w http.ResponseWriter, r *http.Request) {
	tags, _, _ := language.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
	locale := selectChangelogLocale([]string{manifest.ChangelogLocale, "zh-CN"}, tags)
	respond(w, changelogResponse{Locale: locale, Entries: splitChangelog(coreChangelogMarkdown[locale])}, nil)
}

// readChangelog 从程序包根读取可用的发行记录，缺少记录时返回空列表。
func readChangelog(root fs.FS, acceptLanguage string) (changelogResponse, error) {
	result := changelogResponse{Locale: manifest.ChangelogLocale, Entries: []changelogEntry{}}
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
		locale := selectChangelogLocale(locales, tags)
		raw, err := fs.ReadFile(root, dir+"/"+locale+manifest.ChangelogExtension)
		if err != nil {
			return result, err
		}
		if len(result.Entries) == 0 {
			result.Locale = locale
		}
		result.Entries = append(result.Entries, changelogEntry{Version: version.Name(), Markdown: string(raw)})
	}
	return result, nil
}

// selectChangelogLocale 优先匹配请求的完整语言标签或同语种记录，否则选缺省语言。
func selectChangelogLocale(locales []string, tags []language.Tag) string {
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
func splitChangelog(markdown string) []changelogEntry {
	entries := []changelogEntry{}
	var current *changelogEntry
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
				current = &changelogEntry{Version: heading[1], Date: strings.TrimSpace(heading[2])}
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
	slices.SortStableFunc(entries, func(a, b changelogEntry) int { return -manifest.CompareChangelogVersions(a.Version, b.Version) })
	return entries
}
