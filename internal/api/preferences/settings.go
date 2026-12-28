package preferences

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/message"
	"github.com/AlonaBot/AlonaBot/internal/api/internal/response"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/policy/operators"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/configenv"
)

type globalDenies struct {
	Users []string `json:"users"`
	Chats []string `json:"chats"`
}

var escapeChat = strings.NewReplacer("%", "%25", "#", "%23")

// Register 注册 Core 设置、下载来源与全局拒绝名单的管理入口。
func (s *Handler) Register(mux *http.ServeMux) {
	s.githubRoutes(mux)
	s.renderRoutes(mux)

	mux.HandleFunc("GET "+adminapi.Prefix+"/core/settings/corrections", func(w http.ResponseWriter, r *http.Request) {
		current := s.Settings.Settings()
		w.Header().Set("Cache-Control", "no-store")
		response.Respond(w, struct {
			Corrections []configschema.Correction `json:"corrections"`
			Unknown     []string                  `json:"unknown"`
		}{current.Corrections, current.Unknown}, nil)
	})

	mux.HandleFunc("POST "+adminapi.Prefix+"/core/settings/prune", func(w http.ResponseWriter, r *http.Request) {
		s.AdminLock.Lock() // Update 会重读磁盘，策略跟随同一次发布的管理员快照。
		defer s.AdminLock.Unlock()
		err := s.Settings.Update(func(doc *settings.Document) error { return doc.Prune() })

		admins := make([]policy.Admin, 0)
		for _, admin := range s.Settings.Settings().Admins {
			admins = append(admins, policy.Admin{AdapterID: admin.AdapterID, UserID: admin.UserID})
		}
		s.Policy.SetAdmins(admins)
		response.Respond(w, struct{}{}, err)
	})

	mux.HandleFunc("GET "+adminapi.Prefix+"/core/default-locale", func(w http.ResponseWriter, r *http.Request) {
		response.Respond(w, struct {
			Locale string `json:"default_locale"`
		}{s.Settings.Settings().DefaultLocale}, nil)
	})
	mux.HandleFunc("PUT "+adminapi.Prefix+"/core/default-locale", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Locale *string `json:"default_locale"`
		}
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		if request.Locale == nil || *request.Locale == "" {
			response.Respond(w, nil, problem.Invalid("default_locale is required"))
			return
		}

		expanded, err := configenv.Expand(*request.Locale)
		if err != nil {
			response.Respond(w, nil, err)
			return
		}
		if expanded == "" {
			response.Respond(w, nil, problem.Invalid("default_locale must not be empty"))
			return
		}

		err = s.Settings.Update(func(doc *settings.Document) error { return doc.Set([]string{"default_locale"}, *request.Locale) })
		response.Respond(w, struct{}{}, err)
	})

	mux.HandleFunc("GET "+adminapi.Prefix+"/core/downloads", func(w http.ResponseWriter, r *http.Request) {
		current := s.Settings.Settings()
		response.Respond(w, downloadSettings{&current.GoDownloadBase, &current.GoProxy, &current.Proxy}, nil)
	})
	mux.HandleFunc("PUT "+adminapi.Prefix+"/core/downloads", func(w http.ResponseWriter, r *http.Request) {
		var request downloadSettings
		if err := response.Decode(r, &request); err != nil {
			response.Respond(w, nil, err)
			return
		}
		response.Respond(w, struct{}{}, s.updateDownloads(request))
	})

	mux.HandleFunc("GET "+adminapi.Prefix+"/core/denies", func(w http.ResponseWriter, r *http.Request) {
		denies, err := s.readDenies(r.Context())
		response.Respond(w, denies, err)
	})
	for _, method := range []string{"PUT", "DELETE"} {
		mux.HandleFunc(method+" "+adminapi.Prefix+"/core/denies", func(w http.ResponseWriter, r *http.Request) {
			var request globalDenies
			if err := response.Decode(r, &request); err != nil {
				response.Respond(w, nil, err)
				return
			}
			response.Respond(w, struct{}{}, s.updateDenies(r.Context(), request, method == "DELETE"))
		})
	}
}

// downloadSettings 是网络代理与源码构建的 Go 下载来源；PUT 时省略或为 null 的字段保持原值。
// proxy 在 Core 启动时写入进程环境，修改后重启 Core 才生效。
type downloadSettings struct {
	GoDownloadBase *string `json:"go_download_base"`
	GoProxy        *string `json:"goproxy"`
	Proxy          *string `json:"proxy"`
}

// updateDownloads 验证本次提供的下载设置，再持久化对应字段，省略的字段保留。
func (s *Handler) updateDownloads(request downloadSettings) error {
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

// readDenies 将持久化拒绝记录按用户和会话分组，保留读取错误。
func (s *Handler) readDenies(ctx context.Context) (globalDenies, error) {
	entries, err := s.Policy.Denies(ctx)
	result := globalDenies{Users: []string{}, Chats: []string{}}
	for _, entry := range entries {
		if entry.Kind == policy.DenyUser {
			result.Users = append(result.Users, entry.AdapterID+":"+entry.SubjectID)
		} else {
			result.Chats = append(result.Chats, entry.AdapterID+":"+escapeChat.Replace(entry.SubjectID))
		}
	}
	return result, err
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

// updateDenies 校验用户和会话列表后，写入全局拒绝名单的增删。
func (s *Handler) updateDenies(ctx context.Context, request globalDenies, remove bool) error {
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
