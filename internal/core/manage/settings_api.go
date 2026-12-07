package manage

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/policy"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/core/state"
)

type globalDenies struct {
	Users []string `json:"users"`
	Chats []string `json:"chats"`
}

var escapeChat = strings.NewReplacer("%", "%25", "#", "%23")
var unescapeChat = strings.NewReplacer("%25", "%", "%23", "#")

// settingsRoutes 注册 Core 设置、下载来源与全局拒绝名单的管理入口。
func (s *Service) settingsRoutes(mux *http.ServeMux) {
	s.githubRoutes(mux)

	mux.HandleFunc("GET /api/v1/core/settings/corrections", func(w http.ResponseWriter, r *http.Request) {
		current := s.opt.Settings.Settings()
		w.Header().Set("Cache-Control", "no-store")
		respond(w, struct {
			Corrections []configschema.Correction `json:"corrections"`
			Unknown     []string                  `json:"unknown"`
		}{current.Corrections, current.Unknown}, nil)
	})

	mux.HandleFunc("POST /api/v1/core/settings/prune", func(w http.ResponseWriter, r *http.Request) {
		s.admins.Lock() // Update 会重读磁盘，策略跟随同一次发布的管理员快照。
		defer s.admins.Unlock()
		err := s.opt.Settings.Update(func(doc *settings.Document) error { return doc.Prune() })

		admins := make([]policy.Admin, 0)
		for _, admin := range s.opt.Settings.Settings().Admins {
			admins = append(admins, policy.Admin{AdapterID: admin.AdapterID, UserID: admin.UserID})
		}
		s.opt.Policy.SetAdmins(admins)
		respond(w, struct{}{}, err)
	})

	mux.HandleFunc("GET /api/v1/core/admins", func(w http.ResponseWriter, r *http.Request) { respond(w, s.Admins(r.Context()), nil) })
	for _, method := range []string{"PUT", "DELETE"} {
		mux.HandleFunc(method+" /api/v1/core/admins", func(w http.ResponseWriter, r *http.Request) {
			var users []string
			if err := decode(r, &users); err != nil {
				respond(w, nil, err)
				return
			}
			respond(w, struct{}{}, s.updateAdmins(users, method == "DELETE"))
		})
	}

	mux.HandleFunc("GET /api/v1/core/default-locale", func(w http.ResponseWriter, r *http.Request) {
		respond(w, struct {
			Locale string `json:"default_locale"`
		}{s.opt.Settings.Settings().DefaultLocale}, nil)
	})
	mux.HandleFunc("PUT /api/v1/core/default-locale", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Locale *string `json:"default_locale"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		if request.Locale == nil || *request.Locale == "" {
			respond(w, nil, invalid("default_locale is required"))
			return
		}

		expanded, err := expandConfiguration(*request.Locale)
		if err != nil {
			respond(w, nil, err)
			return
		}
		if expanded == "" {
			respond(w, nil, invalid("default_locale must not be empty"))
			return
		}

		err = s.opt.Settings.Update(func(doc *settings.Document) error { return doc.Set([]string{"default_locale"}, *request.Locale) })
		respond(w, struct{}{}, err)
	})

	mux.HandleFunc("GET /api/v1/core/downloads", func(w http.ResponseWriter, r *http.Request) {
		current := s.opt.Settings.Settings()
		respond(w, downloadSettings{&current.GoDownloadBase, &current.GoProxy, &current.Proxy}, nil)
	})
	mux.HandleFunc("PUT /api/v1/core/downloads", func(w http.ResponseWriter, r *http.Request) {
		var request downloadSettings
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, struct{}{}, s.updateDownloads(request))
	})

	mux.HandleFunc("GET /api/v1/core/denies", func(w http.ResponseWriter, r *http.Request) {
		denies, err := s.readDenies(r.Context())
		respond(w, denies, err)
	})
	for _, method := range []string{"PUT", "DELETE"} {
		mux.HandleFunc(method+" /api/v1/core/denies", func(w http.ResponseWriter, r *http.Request) {
			var request globalDenies
			if err := decode(r, &request); err != nil {
				respond(w, nil, err)
				return
			}
			respond(w, struct{}{}, s.updateDenies(r.Context(), request, method == "DELETE"))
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
func (s *Service) updateDownloads(request downloadSettings) error {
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
		expanded, err := expandConfiguration(*field.value)
		if err != nil {
			return err
		}
		if err := field.check(expanded.(string)); err != nil {
			return invalid(field.key + ": " + err.Error())
		}
	}

	// 2. 只写入本次提供的字段，保存请求原文以保留环境变量引用。
	return s.opt.Settings.Update(func(doc *settings.Document) error {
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

// updateAdmins 校验管理员身份，按 remove 替换名单或从现有名单删除指定成员。
func (s *Service) updateAdmins(users []string, remove bool) error {
	// 1. 展开并校验请求中的管理员身份，整份替换时拒绝重复身份。
	if users == nil {
		return invalid("admins must be a string array")
	}
	resolved := make([]string, 0, len(users))
	for _, user := range users {
		expanded, err := expandConfiguration(user)
		if err != nil {
			return err
		}
		identity := expanded.(string)
		if _, _, err := parseSubject(identity, false); err != nil {
			return err
		}
		if !remove && slices.Contains(resolved, identity) {
			return invalid("duplicate admin: " + identity)
		}
		resolved = append(resolved, identity)
	}

	// 2. 同 CLI 的增删共用管理员锁；整份替换也由同一个设置文件与策略发布。
	s.admins.Lock()
	defer s.admins.Unlock()
	if remove {
		// 保留未删除用户的环境变量原文，避免从有效快照回写展开后的身份。
		raw, err := os.ReadFile(filepath.Join(filepath.Dir(s.opt.Packages), settings.FileName))
		if err != nil {
			return err
		}
		var document struct {
			Admins []string `json:"admins"`
		}
		if err := json.Unmarshal(raw, &document); err != nil {
			return err
		}

		remaining := make([]string, 0, len(document.Admins))
		for _, original := range document.Admins {
			expanded, err := expandConfiguration(original)
			if err != nil {
				return err
			}
			if !slices.Contains(resolved, expanded.(string)) {
				remaining = append(remaining, original)
			}
		}
		users = remaining
	}

	// 3. 写回名单，再按实际生效的设置刷新内存策略，即使目录同步失败也采用已发布快照。
	err := s.opt.Settings.Update(func(doc *settings.Document) error { return doc.Set([]string{"admins"}, users) })
	admins := make([]policy.Admin, 0)
	for _, admin := range s.opt.Settings.Settings().Admins {
		admins = append(admins, policy.Admin{AdapterID: admin.AdapterID, UserID: admin.UserID})
	}
	s.opt.Policy.SetAdmins(admins)
	return err
}

// readDenies 将持久化拒绝记录按用户和会话分组，保留读取错误。
func (s *Service) readDenies(ctx context.Context) (globalDenies, error) {
	entries, err := s.opt.Policy.Denies(ctx)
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
		return "", "", invalid("subject must be <adapter_id>:<external_id>")
	}
	if !validAdapterID(adapterID) {
		return "", "", invalid("invalid subject adapter ID")
	}
	if chat {
		if strings.Contains(subject, "#") {
			return "", "", invalid("chat deny must not contain a thread")
		}
		decoded := unescapeChat.Replace(subject)
		if escapeChat.Replace(decoded) != subject {
			return "", "", invalid("invalid chat string encoding")
		}
		subject = decoded
	}
	return adapterID, subject, nil
}

// updateDenies 校验用户和会话列表后，写入全局拒绝名单的增删。
func (s *Service) updateDenies(ctx context.Context, request globalDenies, remove bool) error {
	// 1. 将用户和会话标识解析为全局拒绝项，全部校验通过后才修改策略。
	if request.Users == nil || request.Chats == nil {
		return invalid("users and chats arrays are required")
	}
	wanted := make([]policy.Deny, 0, len(request.Users)+len(request.Chats))
	for _, group := range []struct {
		kind   policy.DenyKind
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
	s.admins.Lock()
	defer s.admins.Unlock()
	if remove {
		for _, entry := range wanted {
			if err := s.opt.Policy.Undeny(ctx, entry.Kind, entry.AdapterID, entry.SubjectID); err != nil {
				return err
			}
		}
		return nil
	}

	// 先增加限制再解除旧项；任一持久化错误立即返回，保留已经提交的实际状态。
	current, err := s.opt.Policy.Denies(ctx)
	if err != nil {
		return err
	}
	for _, entry := range wanted {
		if err := s.opt.Policy.Deny(ctx, entry.Kind, entry.AdapterID, entry.SubjectID); err != nil {
			return err
		}
	}

	for _, entry := range current {
		if !slices.Contains(wanted, entry) {
			if err := s.opt.Policy.Undeny(ctx, entry.Kind, entry.AdapterID, entry.SubjectID); err != nil {
				return err
			}
		}
	}
	return nil
}

// instanceRoutes 注册 Adapter Schema 查询与实例配置管理入口。
func (s *Service) instanceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/adapters/{adapter_id}/instance-schema", func(w http.ResponseWriter, r *http.Request) {
		owner, err := s.adapterPackage(r.Context(), r.PathValue("adapter_id"))
		if err != nil {
			respond(w, nil, err)
			return
		}
		schema, err := s.opt.InstanceSchema(r.Context(), owner)
		if err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, json.RawMessage(schema.Canonical()), nil)
	})

	mux.HandleFunc("GET /api/v1/adapters/{adapter_id}/instances/{instance_id}", func(w http.ResponseWriter, r *http.Request) {
		s.instances.Lock()
		defer s.instances.Unlock()
		adapterID, instanceID := r.PathValue("adapter_id"), r.PathValue("instance_id")
		owner, err := s.adapterPackage(r.Context(), adapterID)
		if err != nil {
			respond(w, nil, err)
			return
		}
		group := s.opt.Settings.Settings().Adapters[adapterID]
		_, found := group.Instances[instanceID]
		if !found {
			respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "adapter instance not found"})
			return
		}

		// 1. 确认实例存在后，用所属组件的 Schema 准备配置与修正记录。
		schema, err := s.opt.InstanceSchema(r.Context(), owner)
		if err != nil {
			respond(w, nil, err)
			return
		}
		_, _, err = s.opt.Settings.PrepareInstances(adapterID, schema)
		if err != nil {
			respond(w, nil, err)
			return
		}

		// 2. 从准备后的设置快照读取该实例的配置和修正记录，遮盖秘密后返回。
		group = s.opt.Settings.Settings().Adapters[adapterID]
		raw := group.Configurations[instanceID]
		var value map[string]any
		if err := decodeConfigObject(raw, &value); err != nil {
			respond(w, nil, err)
			return
		}
		for _, path := range schema.SecretPaths() {
			redactSecretPath(value, path)
		}
		w.Header().Set("Cache-Control", "no-store")
		respond(w, struct {
			Config      map[string]any            `json:"config"`
			Corrections []configschema.Correction `json:"corrections"`
			Unknown     []string                  `json:"unknown"`
		}{value, group.Corrections[instanceID], group.Unknown[instanceID]}, nil)
	})

	mux.HandleFunc("POST /api/v1/adapters/{adapter_id}/instances/{instance_id}/prune", func(w http.ResponseWriter, r *http.Request) {
		s.instances.Lock()
		defer s.instances.Unlock()
		adapterID, instanceID := r.PathValue("adapter_id"), r.PathValue("instance_id")
		owner, err := s.adapterPackage(r.Context(), adapterID)
		if err != nil {
			respond(w, nil, err)
			return
		}
		if _, found := s.opt.Settings.Settings().Adapters[adapterID].Instances[instanceID]; !found {
			respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "adapter instance not found"})
			return
		}

		unlock := s.lock(owner)
		defer unlock()
		schema, err := s.opt.InstanceSchema(r.Context(), owner)
		if err != nil {
			respond(w, nil, err)
			return
		}
		err = s.opt.Settings.Update(func(doc *settings.Document) error { return doc.PruneInstance(adapterID, instanceID, schema) })
		respond(w, struct{}{}, err)
	})

	mux.HandleFunc("PUT /api/v1/adapters/{adapter_id}/instances/{instance_id}", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Config json.RawMessage `json:"config"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		respond(w, struct{}{}, s.writeInstance(r.Context(), r.PathValue("adapter_id"), r.PathValue("instance_id"), request.Config))
	})

	mux.HandleFunc("DELETE /api/v1/adapters/{adapter_id}/instances/{instance_id}", func(w http.ResponseWriter, r *http.Request) {
		respond(w, struct{}{}, s.removeInstance(r.Context(), r.PathValue("adapter_id"), r.PathValue("instance_id")))
	})
}

// adapterPackage 查询平台当前采用的 Adapter 安装包，未找到时返回错误。
func (s *Service) adapterPackage(ctx context.Context, adapterID string) (string, error) {
	group := s.opt.Settings.Settings().Adapters[adapterID]
	installs, err := s.opt.Store.Installs(ctx)
	if err != nil {
		return "", err
	}
	for _, in := range installs {
		if in.Role == state.RoleAdapter && in.AdapterID == adapterID && !in.Uninstalled {
			if group.Package != "" && group.Package != in.PluginID {
				return "", precondition("adapter configuration belongs to another component")
			}
			return in.PluginID, nil
		}
	}
	return "", &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "adapter not found"}
}

// writeInstance 校验并保存 Adapter 实例配置，保留请求中未替换的 secret。
func (s *Service) writeInstance(ctx context.Context, adapterID, instanceID string, raw []byte) error {
	if len(instanceID) > validate.MaxPluginIDLen || !instanceName.MatchString(instanceID) {
		return invalid("invalid adapter instance name")
	}
	s.instances.Lock()
	defer s.instances.Unlock()
	owner, err := s.adapterPackage(ctx, adapterID)
	if err != nil {
		return err
	}
	unlock := s.lock(owner)
	defer unlock()
	for id, group := range s.opt.Settings.Settings().Adapters {
		if _, exists := group.Instances[instanceID]; exists && id != adapterID {
			return existsInstance(instanceID)
		}
	}
	schema, err := s.opt.InstanceSchema(ctx, owner)
	if err != nil {
		return err
	}
	canonical, err := config.Canonical(raw)
	if err != nil {
		return err
	}
	var value map[string]any
	if err := decodeConfigObject(canonical, &value); err != nil {
		return err
	}
	if err := rejectSecretMarkers(value); err != nil {
		return err
	}

	// 1. 从未展开的磁盘文档保留省略的 secret，完整引用始终按原文写回。
	original, err := s.originalInstance(adapterID, instanceID)
	if err != nil {
		return err
	}
	for _, path := range schema.SecretPaths() {
		preserveInstanceSecret(value, original, path)
	}
	schema.Complete(value)
	expanded, err := expandConfiguration(value)
	if err != nil {
		return err
	}
	if err := schema.Validate(expanded.(map[string]any)); err != nil {
		return err
	}

	// 2. 显式编辑经 Update 提交，其他实例只校正运行副本。
	replacement, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, problems, err := s.opt.Settings.PrepareInstances(adapterID, schema, map[string]json.RawMessage{instanceID: replacement})
	if err != nil {
		return err
	}
	if len(problems) != 0 {
		return precondition(fmt.Sprintf("adapter instances require attention: %v", problems))
	}

	// 3. 提交后更新默认实例选择，运行实例仍由统一启停入口管理。
	err = s.opt.Settings.Update(func(doc *settings.Document) error {
		return doc.Set([]string{"adapters", adapterID, "package"}, owner)
	})
	s.opt.Adapters.SetDefaults(s.opt.Settings.Settings().DefaultInstances())
	if err != nil {
		return err
	}
	return s.opt.ForgetInstance(ctx, owner, instanceID)
}

// originalInstance 从磁盘读取未经环境变量展开的实例配置。
func (s *Service) originalInstance(adapterID, instanceID string) (map[string]any, error) {
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(s.opt.Packages), settings.FileName))
	if err != nil {
		return nil, err
	}
	var document struct {
		Adapters map[string]struct {
			Instances map[string]json.RawMessage `json:"instances"`
		} `json:"adapters"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, err
	}
	original := make(map[string]any)
	if instance, ok := document.Adapters[adapterID].Instances[instanceID]; ok {
		if err := decodeConfigObject(instance, &original); err != nil {
			return nil, err
		}
	}
	return original, nil
}

// preserveInstanceSecret 按非空 secret 路径将省略的旧字段回填到 value。
// 原地更新匹配的对象，保留显式提交的值和数组长度。
func preserveInstanceSecret(value, original any, path []string) {
	if array, ok := value.([]any); ok && path[0] == "*" {
		prior, _ := original.([]any)
		for index, child := range array {
			if index < len(prior) {
				preserveInstanceSecret(child, prior[index], path[1:])
			}
		}
		return
	}
	current, ok := value.(map[string]any)
	prior, wasObject := original.(map[string]any)
	if !ok || !wasObject {
		return
	}
	key := path[0]
	old, present := prior[key]
	if !present {
		return
	}
	next, present := current[key]
	if !present {
		current[key] = old
		return
	}
	if len(path) > 1 {
		preserveInstanceSecret(next, old, path[1:])
	}
}

// redactSecretPath 将匹配路径的值替换为公开的 secret 状态，保留其余字段。
func redactSecretPath(value any, path []string) {
	if len(path) == 0 {
		return
	}

	if array, ok := value.([]any); ok {
		for index, child := range array {
			if path[0] == "*" || path[0] == strconv.Itoa(index) {
				if len(path) == 1 {
					array[index] = secretState(child)
				} else {
					redactSecretPath(child, path[1:])
				}
			}
		}
		return
	}

	object, ok := value.(map[string]any)
	if !ok {
		return
	}
	child, found := object[path[0]]
	if !found {
		return
	}

	if len(path) == 1 {
		object[path[0]] = secretState(child)
		return
	}
	redactSecretPath(child, path[1:])
}

// secretState 将实例秘密值投影为设置状态标记，保留已有标记的布尔值。
func secretState(value any) map[string]bool {
	if set, masked := secretMask(value); masked {
		return map[string]bool{"$secret_set": set}
	}
	return map[string]bool{"$secret_set": value != "" && value != nil}
}
