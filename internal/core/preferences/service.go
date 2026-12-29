// Package preferences 管理 Core 的全局设置、下载策略、GitHub 发布查询、渲染服务与全局拒绝名单。
package preferences

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/message"
	"github.com/AlonaBot/AlonaBot/internal/core/github"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/policy/operators"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/configenv"
)

var escapeChat = strings.NewReplacer("%", "%25", "#", "%23")

// Service 协调全局设置读写、GitHub 发布汇总、渲染服务探活与全局拒绝名单更新。
type Service struct {
	AdminLock  *sync.Mutex
	GitHub     *github.Client
	HTTPClient *http.Client
	Policy     *policy.Policy
	Settings   *settings.File
	Store      *component.Store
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

// GlobalDenies 表示按用户和会话分组的全局拒绝名单。
type GlobalDenies struct {
	Users []string `json:"users"`
	Chats []string `json:"chats"`
}

// SettingsCorrections 读取当前设置快照中的校正记录与未知字段。
func (s *Service) SettingsCorrections() SettingsCorrections {
	current := s.Settings.Settings()
	return SettingsCorrections{Corrections: current.Corrections, Unknown: current.Unknown}
}

// PruneSettings 清理配置文件中的未知字段，并按同一次发布的管理员快照同步策略。
func (s *Service) PruneSettings() error {
	s.AdminLock.Lock() // Update 会重读磁盘，策略跟随同一次发布的管理员快照。
	defer s.AdminLock.Unlock()
	err := s.Settings.Update(func(doc *settings.Document) error { return doc.Prune() })

	admins := make([]policy.Admin, 0)
	for _, admin := range s.Settings.Settings().Admins {
		admins = append(admins, policy.Admin{AdapterID: admin.AdapterID, UserID: admin.UserID})
	}
	s.Policy.SetAdmins(admins)
	return err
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

// Denies 将持久化拒绝记录按用户和会话分组，保留读取错误。
func (s *Service) Denies(ctx context.Context) (GlobalDenies, error) {
	entries, err := s.Policy.Denies(ctx)
	result := GlobalDenies{Users: []string{}, Chats: []string{}}
	for _, entry := range entries {
		if entry.Kind == policy.DenyUser {
			result.Users = append(result.Users, entry.AdapterID+":"+entry.SubjectID)
		} else {
			result.Chats = append(result.Chats, entry.AdapterID+":"+escapeChat.Replace(entry.SubjectID))
		}
	}
	return result, err
}

// UpdateDenies 校验用户和会话列表后，在管理员锁内执行全局拒绝名单的删除或全量替换。
func (s *Service) UpdateDenies(ctx context.Context, request GlobalDenies, remove bool) error {
	// 1. 将用户和会话标识解析为全局拒绝项，全部校验通过后才修改策略。
	if request.Users == nil || request.Chats == nil {
		return problem.Invalid("users and chats arrays are required")
	}
	wanted := make([]policy.Deny, 0, len(request.Users)+len(request.Chats))
	for _, group := range []struct {
		kind   policy.DenySubject
		values []string
	}{{policy.DenyUser, request.Users}, {policy.DenyChat, request.Chats}} {
		for _, value := range group.values {
			adapter, subject, err := parseSubject(value, group.kind == policy.DenyChat)
			if err != nil {
				return err
			}
			wanted = append(wanted, policy.Deny{Kind: group.kind, AdapterID: adapter, SubjectID: subject})
		}
	}

	// 2. 在管理锁内删除指定项或替换全量名单。
	s.AdminLock.Lock()
	defer s.AdminLock.Unlock()
	if remove {
		for _, entry := range wanted {
			if err := s.Policy.Undeny(ctx, entry.Kind, entry.AdapterID, entry.SubjectID); err != nil {
				return err
			}
		}
		return nil
	}

	// 先增加限制再解除旧项；任一持久化错误立即返回，保留已经提交的实际状态。
	current, err := s.Policy.Denies(ctx)
	if err != nil {
		return err
	}
	for _, entry := range wanted {
		if err := s.Policy.Deny(ctx, entry.Kind, entry.AdapterID, entry.SubjectID); err != nil {
			return err
		}
	}

	for _, entry := range current {
		if !slices.Contains(wanted, entry) {
			if err := s.Policy.Undeny(ctx, entry.Kind, entry.AdapterID, entry.SubjectID); err != nil {
				return err
			}
		}
	}
	return nil
}

// parseSubject 解析平台和外部标识，并按用户或会话规则校验主体。
func parseSubject(value string, chat bool) (string, string, error) {
	adapterID, subject, found := strings.Cut(value, ":")
	if !found || subject == "" {
		return "", "", problem.Invalid("subject must be <adapter_id>:<external_id>")
	}
	if !operators.ValidAdapterID(adapterID) {
		return "", "", problem.Invalid("invalid subject adapter ID")
	}
	if chat {
		_, _, id, thread, err := message.ParseSID(value)
		if err != nil {
			return "", "", problem.Invalid(err.Error())
		}
		if thread != "" {
			return "", "", problem.Invalid("chat deny must not contain a thread")
		}
		chatType, _, _ := strings.Cut(subject, ":")
		subject = chatType + ":" + id
	}
	return adapterID, subject, nil
}
