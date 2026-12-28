package response

import (
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"golang.org/x/text/language"
)

// MatchLocale 优先匹配请求的完整语言标签或同语种版本，否则选缺省语言。
func MatchLocale(locales []string, tags []language.Tag) string {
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
