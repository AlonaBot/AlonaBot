package releasenotes

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
)

const source = manifest.ChangelogLocale + manifest.ChangelogExtension

// CheckPackage 核对包内变更日志布局、版本、语言文件及 UTF-8 编码。
func CheckPackage(dir, version string) error {
	// 1. 判定包采用单文件还是按版本组织的发行说明，拒绝两者并存。
	single, err := os.Lstat(filepath.Join(dir, manifest.ChangelogFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	hasSingle := err == nil

	directory, err := os.Lstat(filepath.Join(dir, manifest.ChangelogDirectory))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	hasDirectory := err == nil
	if hasSingle && hasDirectory {
		return fmt.Errorf("%s and %s must not both exist", manifest.ChangelogFile, manifest.ChangelogDirectory)
	}

	read := func(name string) error {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		if !utf8.Valid(raw) {
			return fmt.Errorf("%s: Markdown must contain valid UTF-8", name)
		}
		return nil
	}

	// 2. 单文件直接校验；按版本组织时须同时核对版本范围、语言文件和源文。
	if hasSingle {
		if !single.Mode().IsRegular() {
			return fmt.Errorf("%s: expected a regular file", manifest.ChangelogFile)
		}
		return read(manifest.ChangelogFile)
	}
	if !hasDirectory {
		return nil
	}
	if !directory.IsDir() {
		return fmt.Errorf("%s: expected a directory", manifest.ChangelogDirectory)
	}

	versions, err := os.ReadDir(filepath.Join(dir, manifest.ChangelogDirectory))
	if err != nil {
		return err
	}
	for _, entry := range versions {
		name := filepath.Join(manifest.ChangelogDirectory, entry.Name())
		if !entry.IsDir() || !manifest.ValidVersion(entry.Name()) {
			return fmt.Errorf("%s: expected a SemVer version directory", name)
		}
		if manifest.CompareChangelogVersions(entry.Name(), version) > 0 {
			return fmt.Errorf("%s: version exceeds manifest version %s", name, version)
		}

		files, err := os.ReadDir(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		hasSource := false
		for _, file := range files {
			path := filepath.Join(name, file.Name())
			locale := strings.TrimSuffix(file.Name(), manifest.ChangelogExtension)
			canonical, err := canonicalChangelogLocale(locale)
			if file.Type() != 0 || !strings.HasSuffix(file.Name(), manifest.ChangelogExtension) || err != nil || canonical != locale {
				return fmt.Errorf("%s: expected a canonical BCP 47 locale Markdown file", path)
			}
			if err := read(path); err != nil {
				return err
			}
			hasSource = hasSource || file.Name() == source
		}

		if !hasSource {
			return fmt.Errorf("%s: source changelog is missing", filepath.Join(name, source))
		}
	}
	return nil
}

// RFC 5646 §2.1 的 language-tag 语法；重复 variant 与 extension singleton 另行检查。
const changelogLanguageTag = `^(?:` +
	`(?:[A-Za-z]{2,3}(?:-[A-Za-z]{3}){0,3}|[A-Za-z]{4}|[A-Za-z]{5,8})` +
	`(?:-[A-Za-z]{4})?(?:-(?:[A-Za-z]{2}|[0-9]{3}))?` +
	`(?:-(?:[A-Za-z0-9]{5,8}|[0-9][A-Za-z0-9]{3}))*` +
	`(?:-[0-9A-WY-Za-wy-z](?:-[A-Za-z0-9]{2,8})+)*` +
	`(?:-[xX](?:-[A-Za-z0-9]{1,8})+)?|[xX](?:-[A-Za-z0-9]{1,8})+)$`

var changelogTagSyntax = regexp.MustCompile(changelogLanguageTag)

// RFC 5646 §2.1 固定的 grandfathered 标签保留其登记大小写。
var changelogGrandfathered = map[string]string{
	"en-gb-oed": "en-GB-oed", "i-ami": "i-ami", "i-bnn": "i-bnn",
	"i-default": "i-default", "i-enochian": "i-enochian", "i-hak": "i-hak",
	"i-klingon": "i-klingon", "i-lux": "i-lux", "i-mingo": "i-mingo",
	"i-navajo": "i-navajo", "i-pwn": "i-pwn", "i-tao": "i-tao",
	"i-tay": "i-tay", "i-tsu": "i-tsu", "sgn-be-fr": "sgn-BE-FR",
	"sgn-be-nl": "sgn-BE-NL", "sgn-ch-de": "sgn-CH-DE", "art-lojban": "art-lojban",
	"cel-gaulish": "cel-gaulish", "no-bok": "no-bok", "no-nyn": "no-nyn",
	"zh-guoyu": "zh-guoyu", "zh-hakka": "zh-hakka", "zh-min": "zh-min",
	"zh-min-nan": "zh-min-nan", "zh-xiang": "zh-xiang",
}

// canonicalChangelogLocale 检查 BCP 47 语法并按 language/script/region 规范大小写；
// extension 与 private-use 保持小写，规则与 Actor.locale 的大小写约定一致。
func canonicalChangelogLocale(locale string) (string, error) {
	// 1. 优先返回历史标签映射，再检查普通标签语法；纯私有标签只统一为小写。
	lower := strings.ToLower(locale)
	if tag, exists := changelogGrandfathered[lower]; exists {
		return tag, nil
	}
	if !changelogTagSyntax.MatchString(locale) {
		return "", fmt.Errorf("invalid BCP 47 tag %q", locale)
	}

	parts := strings.Split(lower, "-")
	if parts[0] == "x" {
		return lower, nil
	}

	// 2. 按扩展边界检查变体与单字符扩展，并统一 Script、Region 的大小写。
	variants := make(map[string]bool)
	singletons := make(map[string]bool)
	extension := false
	for i := 1; i < len(parts); i++ {
		part := parts[i]
		if len(part) == 1 {
			if part == "x" {
				break // private-use 后的单字符属于私有内容。
			}
			if singletons[part] {
				return "", fmt.Errorf("duplicate extension %q in BCP 47 tag %q", part, locale)
			}
			singletons[part] = true
			extension = true
		}
		if extension {
			continue
		}

		if len(part) >= 5 || len(part) == 4 && part[0] >= '0' && part[0] <= '9' {
			if variants[part] {
				return "", fmt.Errorf("duplicate variant %q in BCP 47 tag %q", part, locale)
			}
			variants[part] = true
		} else if len(part) == 4 {
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		} else if len(part) == 2 {
			parts[i] = strings.ToUpper(part)
		}
	}

	return strings.Join(parts, "-"), nil
}
