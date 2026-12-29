// Package preferences 管理 Core 的缺省语言、下载来源、GitHub 设置与发布查询。
package preferences

import (
	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/policy/operators"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/configenv"
)

// Service 读写全局设置，并汇总已安装组件的 GitHub 发布。
type Service struct {
	Admins   *operators.Roster
	GitHub   *github.Client
	Settings *settings.File
	Store    *component.Store
}

// SettingsCorrections 表示配置文件加载时记录的自动校正与未知键列表。
type SettingsCorrections struct {
	Corrections []configschema.Correction `json:"corrections"`
	Unknown     []string                  `json:"unknown"`
}

// DownloadSettings 表示网络代理与源码构建的 Go 下载来源；更新时省略或为 null 的字段保持原值。
// proxy 在 Core 启动时写入进程环境，修改后重启 Core 才生效。
type DownloadSettings struct {
	GoDownloadBase *string `json:"go_download_base"`
	GoProxy        *string `json:"goproxy"`
	Proxy          *string `json:"proxy"`
}

// SettingsCorrections 读取当前设置快照中的校正记录与未知字段。
func (s *Service) SettingsCorrections() SettingsCorrections {
	current := s.Settings.Settings()
	return SettingsCorrections{Corrections: current.Corrections, Unknown: current.Unknown}
}

// PruneSettings 清理配置文件中的未知字段，并按同一次发布的管理员名单同步策略。
func (s *Service) PruneSettings() error {
	return s.Admins.UpdateSettings(func(doc *settings.Document) error { return doc.Prune() })
}

// DefaultLocale 返回当前设置的默认语言标签。
func (s *Service) DefaultLocale() string {
	return s.Settings.Settings().DefaultLocale
}

// UpdateDefaultLocale 校验并持久化默认语言标签，保存原文以保留环境变量引用。
func (s *Service) UpdateDefaultLocale(locale *string) error {
	if locale == nil || *locale == "" {
		return problem.Invalid("default_locale is required")
	}

	expanded, err := configenv.Expand(*locale)
	if err != nil {
		return err
	}
	if expanded == "" {
		return problem.Invalid("default_locale must not be empty")
	}

	return s.Settings.Update(func(doc *settings.Document) error { return doc.Set([]string{"default_locale"}, *locale) })
}

// Downloads 读取当前生效的 Go 下载源和网络代理设置。
func (s *Service) Downloads() DownloadSettings {
	current := s.Settings.Settings()
	return DownloadSettings{GoDownloadBase: &current.GoDownloadBase, GoProxy: &current.GoProxy, Proxy: &current.Proxy}
}

// UpdateDownloads 校验本次提供的下载设置并持久化对应字段，省略的字段保持原值。
func (s *Service) UpdateDownloads(request DownloadSettings) error {
	fields := []struct {
		key   string
		value *string
		check func(string) error
	}{
		{"go_download_base", request.GoDownloadBase, settings.ValidateURLPrefix},
		{"goproxy", request.GoProxy, settings.ValidateGoProxy},
		{"proxy", request.Proxy, settings.ValidateProxy},
	}

	// 1. 对本次提供的字段展开环境变量，并用各自的规则校验展开值。
	for _, field := range fields {
		if field.value == nil {
			continue
		}
		expanded, err := configenv.Expand(*field.value)
		if err != nil {
			return err
		}
		if err := field.check(expanded.(string)); err != nil {
			return problem.Invalid(field.key + ": " + err.Error())
		}
	}

	// 2. 只写入本次提供的字段，保存请求原文以保留环境变量引用。
	return s.Settings.Update(func(doc *settings.Document) error {
		for _, field := range fields {
			if field.value != nil {
				if err := doc.Set([]string{field.key}, *field.value); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
