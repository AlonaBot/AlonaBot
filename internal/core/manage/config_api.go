package manage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/adminauth"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/options"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"golang.org/x/text/language"
)

type pendingConfig struct {
	BaseGeneration string             `json:"base_generation"`
	BaseRevision   uint64             `json:"base_revision"`
	Operation      *configApplyResult `json:"operation,omitempty"`
	Config         json.RawMessage    `json:"config"`
}

type pluginConfig struct {
	ActiveGeneration string                     `json:"active_generation"`
	ActiveRevision   uint64                     `json:"active_revision"`
	Active           json.RawMessage            `json:"active"`
	Pending          *pendingConfig             `json:"pending"`
	Schema           json.RawMessage            `json:"schema"`
	I18n             map[string]json.RawMessage `json:"i18n"`
	Messages         map[string]json.RawMessage `json:"messages"`
	Corrections      []configschema.Correction  `json:"corrections"`
	Unknown          []string                   `json:"unknown"`
}

// configurations 创建绑定 Core 状态库与数据目录的配置服务。
func (s *Service) configurations() *config.Service {
	return config.New(s.opt.Store.Component, filepath.Dir(s.opt.Packages))
}

// configRoutes 注册配置读取、编辑、应用和秘密值揭示入口。
func (s *Service) configRoutes(mux *http.ServeMux, auth *adminauth.Auth) {
	s.configApplyRoutes(mux)

	mux.HandleFunc("GET /api/v2/plugins/{id}/config", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.readConfig(r.Context(), r.PathValue("id"))
		respond(w, result, err)
	})
	mux.HandleFunc("POST /api/v2/plugins/{id}/config/prune", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.pruneConfig(r.Context(), r.PathValue("id"))
		respond(w, result, err)
	})

	for _, method := range []string{"PUT", "PATCH"} {
		mux.HandleFunc(method+" /api/v2/plugins/{id}/config/pending", func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				BaseGeneration *string         `json:"base_generation"`
				BaseRevision   *uint64         `json:"base_revision"`
				Config         json.RawMessage `json:"config"`
				Patch          json.RawMessage `json:"patch"`
			}
			if err := decode(r, &request); err != nil {
				respond(w, nil, err)
				return
			}
			if request.BaseGeneration == nil {
				respond(w, nil, invalid("base_generation is required"))
				return
			}

			raw := request.Config
			if method == "PATCH" {
				raw = request.Patch
			}
			result, err := s.writeConfig(r.Context(), r.PathValue("id"), request.BaseGeneration, raw, method == "PATCH", request.BaseRevision)
			respond(w, result, err)
		})
	}

	mux.HandleFunc("DELETE /api/v2/plugins/{id}/config/pending", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		unlock := s.lock(id)
		defer unlock()
		if s.codeConfig(id) != nil {
			respond(w, nil, errCodeComponentConfig)
			return
		}
		_, err := s.installed(r.Context(), id)
		if err == nil {
			err = s.configurations().Discard(r.Context(), id)
		}
		respond(w, struct{}{}, err)
	})

	mux.HandleFunc("POST /api/v2/plugins/{id}/reload", func(w http.ResponseWriter, r *http.Request) {
		respond(w, struct{}{}, s.Reload(r.Context(), r.PathValue("id"), false))
	})
	mux.HandleFunc("POST /api/v2/plugins/{id}/config/import", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.writeConfig(r.Context(), r.PathValue("id"), nil, nil, false, nil)
		respond(w, result, err)
	})

	mux.HandleFunc("POST /api/v2/secrets/{plugin}/{path}/reveal", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Token string `json:"token"`
		}
		if err := decode(r, &request); err != nil {
			respond(w, nil, err)
			return
		}
		if !auth.Reauthenticate(r, request.Token) {
			respond(w, nil, denied("secret reauthentication failed"))
			return
		}

		value, err := s.reveal(r.Context(), r.PathValue("plugin"), r.PathValue("path"))
		if err == nil {
			w.Header().Set("Cache-Control", "no-store")
			slog.Info(fmt.Sprintf("Revealed the secret at %s for component %s through the management API", r.PathValue("path"), r.PathValue("plugin")), "plugin_id", r.PathValue("plugin"), "path", r.PathValue("path"))
		}
		respond(w, struct {
			Value string `json:"value"`
		}{value}, err)
	})
}

// configResources 从组件声明资源读取配置 Schema、翻译和消息示例。
func (s *Service) configResources(ctx context.Context, id string) (json.RawMessage, map[string]json.RawMessage, map[string]json.RawMessage, error) {
	// 1. 拒绝静态 WebUI，再从开发源或安装目录读取可选的 Schema 和本地化文件。
	in, err := s.installed(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	if in.Role == component.RoleWebUI && in.Entrypoint == "" {
		return nil, nil, nil, invalid("webui has no config")
	}

	var raw []byte
	var files map[string][]byte
	if in.Source == component.DevelopmentSource {
		raw, files, err = s.opt.DevelopmentConfig(id)
		if err != nil {
			return nil, nil, nil, err
		}
	} else {
		directory := s.directory(in)
		raw, err = os.ReadFile(filepath.Join(directory, "plugin_config_schema.json"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil, err
		}

		files = make(map[string][]byte)
		entries, err := os.ReadDir(filepath.Join(directory, "i18n"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			content, err := os.ReadFile(filepath.Join(directory, "i18n", entry.Name()))
			if err != nil {
				return nil, nil, nil, err
			}
			files[entry.Name()] = content
		}
	}

	// 2. 将存在的 Schema 校验并转换为标准形式，供下游读取声明。
	var schema json.RawMessage
	if len(raw) > 0 {
		parsed, problems := configschema.Parse(raw)
		if len(problems) != 0 {
			return nil, nil, nil, invalid(fmt.Sprintf("invalid config schema: %v", problems))
		}
		schema = parsed.Canonical()
	}

	// 3. 按语言汇总本地化文件的 config 和 messages 字段。
	translations := make(map[string]json.RawMessage)
	messages := make(map[string]json.RawMessage)
	for name, content := range files {
		var roots map[string]json.RawMessage
		if err := json.Unmarshal(content, &roots); err != nil {
			return nil, nil, nil, fmt.Errorf("read config translations %s: %w", name, err)
		}
		tag := strings.TrimSuffix(name, ".json")
		if value, ok := roots["messages"]; ok {
			messages[tag] = value
		}
		if config, ok := roots["config"]; ok {
			translations[tag] = config
		}
	}

	return schema, translations, messages, nil
}

// errCodeComponentConfig 表示管理端只允许查看宿主登记的配置。
var errCodeComponentConfig = precondition("component configuration is supplied by code")

// codeConfig 读取只在本次 Core 生效的组件配置，文件配置返回 nil。
func (s *Service) codeConfig(id string) json.RawMessage {
	if s.opt.CodeConfig != nil {
		return s.opt.CodeConfig(id)
	}
	return nil
}

// configSnapshot 在包管理锁内读取 Active 与有效 Pending，写入时优先编辑 Pending。
func (s *Service) configSnapshot(ctx context.Context, id string) (active string, snapshot []byte, pending *pendingConfig, err error) {
	active, err = s.opt.Store.Component.Active(ctx, id)
	if err != nil {
		return
	}
	if raw := s.codeConfig(id); raw != nil {
		return active, raw, nil, nil
	}
	snapshot = []byte("{}")
	if active != "" {
		var stored string
		stored, err = s.opt.Store.Component.EffectiveGenerationConfig(ctx, active)
		if err != nil {
			return
		}
		snapshot = []byte(stored)
	}
	stored, found, err := s.configurations().Pending(ctx, id)
	if err != nil {
		return
	}
	if found {
		pending = &pendingConfig{BaseGeneration: stored.BaseGeneration, BaseRevision: stored.BaseRevision, Config: stored.ConfigJSON}
	}
	return
}

// readConfig 在组件锁内读取配置声明与有效配置，并遮盖 secret。
func (s *Service) readConfig(ctx context.Context, id string) (pluginConfig, error) {
	unlock := s.lock(id)
	defer unlock()

	// 1. 在同一组件锁下读取配置声明和 Active、Pending 快照。
	schema, translations, messages, err := s.configResources(ctx, id)
	if err != nil {
		return pluginConfig{}, err
	}
	active, snapshot, pending, err := s.configSnapshot(ctx, id)
	if err != nil {
		return pluginConfig{}, err
	}

	// 2. 遮盖两份快照中的秘密，避免将待应用配置的秘密带入管理响应。
	redacted, err := s.redactConfig(ctx, active, schema, snapshot)
	if err != nil {
		return pluginConfig{}, err
	}
	if pending != nil {
		pending.Config, err = s.redactConfig(ctx, active, schema, pending.Config)
		if err != nil {
			return pluginConfig{}, err
		}
	}

	// 3. 返回 Active 的修正记录、有效配置中的未知路径和当前修订。
	corrections := []configschema.Correction{}
	if active != "" && s.codeConfig(id) == nil {
		current, readErr := s.opt.Store.Component.CurrentConfig(ctx, id)
		err = readErr
		if err == nil {
			err = json.Unmarshal([]byte(current.Corrections), &corrections)
		}
		if err != nil {
			return pluginConfig{}, err
		}
	}

	_, unknown, err := unknownConfig(schema, snapshot, false)
	if err != nil {
		return pluginConfig{}, err
	}
	current, err := s.opt.Store.Component.CurrentConfig(ctx, id)
	if err != nil {
		return pluginConfig{}, err
	}
	return pluginConfig{ActiveRevision: current.Revision, ActiveGeneration: active, Active: redacted, Pending: pending, Schema: schema,
		I18n: translations, Messages: messages, Corrections: corrections, Unknown: unknown}, nil
}

// redactConfig 同时隐藏引用和旧导入入口尚未抽取的明文 Pending，保留旧代次的秘密路径。
func (s *Service) redactConfig(ctx context.Context, active string, schema, snapshot []byte) ([]byte, error) {
	// 1. 先用秘密存储的规则隐藏快照中的秘密引用。
	redacted, err := secret.New(s.opt.Store.Component).Redact(snapshot)
	if err != nil {
		return nil, err
	}

	// 2. 合并 Schema 和 Active 代次的秘密路径，旧代次中的路径也须遮盖。
	var paths [][]string
	if len(schema) != 0 {
		parsed, _ := configschema.Parse(schema) // configResources 已校验安装包中的声明。
		paths = parsed.SecretPaths()
	}
	if active != "" {
		kept, err := s.opt.Store.Component.EffectiveGenerationSecretPaths(ctx, active)
		if err != nil {
			return nil, err
		}
		for _, path := range kept {
			parts := strings.Split(path, ".")
			for index, part := range parts {
				parts[index] = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "."), "~0", "~")
			}
			paths = append(paths, parts)
		}
	}

	// 3. 对引用已遮盖的配置按去重后的路径隐藏剩余值，再编码为 JSON。
	var value map[string]any
	if err := decodeConfigObject(redacted, &value); err != nil {
		return nil, err
	}
	slices.SortFunc(paths, slices.Compare[[]string])
	for _, path := range slices.CompactFunc(paths, slices.Equal) {
		redactSecretPath(value, path)
	}
	return json.Marshal(value)
}

// writeConfig 在组件锁内写入完整配置或补丁，保留基线修订号校验。
func (s *Service) writeConfig(ctx context.Context, id string, base *string, raw []byte, patch bool, revision *uint64) (*pendingConfig, error) {
	unlock := s.lock(id)
	defer unlock()
	return s.writeConfigLocked(ctx, id, base, raw, patch, revision)
}

// writeConfigLocked 由配置写入与重载入口在同一包锁内调用。
func (s *Service) writeConfigLocked(ctx context.Context, id string, base *string, raw []byte, patch bool, revision *uint64) (*pendingConfig, error) {
	if s.codeConfig(id) != nil {
		return nil, errCodeComponentConfig
	}
	schema, _, _, err := s.configResources(ctx, id)
	if err != nil {
		return nil, err
	}
	active, previous, pending, err := s.configSnapshot(ctx, id)
	if err != nil {
		return nil, err
	}
	currentRevision, err := s.opt.Store.Component.CurrentConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	if revision != nil && *revision != currentRevision.Revision {
		return nil, &configConflict{precondition("base revision is not the current active configuration")}
	}
	if base != nil && *base != active {
		return nil, &configConflict{precondition("base generation is not the current active generation")}
	}
	if pending != nil {
		previous = pending.Config
	}

	// 1. 导入也走同一秘密抽取路径，磁盘文件中的明文不会直接进入 Pending。
	if base == nil && raw == nil {
		if _, development := s.opt.Development[id]; development {
			raw, err = os.ReadFile(filepath.Join(filepath.Dir(s.opt.Packages), "plugins", id, config.SnapshotFile))
			if errors.Is(err, os.ErrNotExist) {
				raw, err = previous, nil
			}
		} else {
			raw, err = s.configurations().Snapshot(ctx, id)
		}
		if err != nil {
			return nil, err
		}
	}
	candidate, err := config.Canonical(raw)
	if err != nil {
		return nil, err
	}
	if _, development := s.opt.Development[id]; base == nil && !development {
		// Core 导出的文件带秘密引用；按所属插件解析后沿用明文提交校验。
		candidate, err = secret.New(s.opt.Store.Component).Resolve(ctx, id, candidate)
		if err != nil {
			return nil, err
		}
	}
	var submitted any
	if err := json.Unmarshal(candidate, &submitted); err != nil {
		return nil, err
	}
	if err := rejectSecretMarkers(submitted); err != nil {
		return nil, err
	}
	if _, development := s.opt.Development[id]; development {
		if base == nil {
			redacted, err := s.redactConfig(ctx, active, schema, candidate)
			return &pendingConfig{BaseGeneration: active, Config: redacted}, err
		}
		return s.writeDevelopmentConfig(ctx, id, active, schema, previous, candidate, patch, revision)
	}
	secrets := secret.New(s.opt.Store.Component)
	var paths []string
	if active != "" {
		paths, err = s.opt.Store.Component.EffectiveGenerationSecretPaths(ctx, active)
		if err != nil {
			return nil, err
		}
	}

	// 2. 先统一旧导入的明文和引用，保留提交对象中省略的秘密；显式 null 继续表示删除。
	plain, err := secrets.Resolve(ctx, id, previous)
	if err != nil {
		return nil, err
	}
	previous, _, err = secrets.Extract(ctx, id, schema, plain, previous, paths)
	if err != nil {
		return nil, err
	}
	var current, prior map[string]any
	if err := decodeConfigObject(candidate, &current); err != nil {
		return nil, err
	}
	if err := decodeConfigObject(previous, &prior); err != nil {
		return nil, err
	}
	preserveSecrets(current, prior)
	candidate, err = json.Marshal(current)
	if err != nil {
		return nil, err
	}
	candidate, err = secrets.Resolve(ctx, id, candidate)
	if err != nil {
		return nil, err
	}
	if patch {
		candidate, err = config.MergePatch(plain, candidate)
		if err != nil {
			return nil, err
		}
	}
	snapshot, _, err := secrets.Extract(ctx, id, schema, candidate, previous, paths)
	if err != nil {
		return nil, err
	}

	// 3. Replace 再次检查 Active，防止候选提交期间的陈旧编辑。
	var saved config.Pending
	if revision == nil {
		saved, err = s.configurations().Replace(ctx, id, active, snapshot)
	} else {
		saved, err = s.configurations().ReplaceRevision(ctx, id, active, *revision, snapshot)
	}
	if err != nil {
		var detail *validate.Error
		if errors.As(err, &detail) && detail.Code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
			return nil, &configConflict{err}
		}
		return nil, err
	}
	redacted, err := secrets.Redact(saved.ConfigJSON)
	return &pendingConfig{BaseGeneration: saved.BaseGeneration, BaseRevision: saved.BaseRevision, Config: redacted}, err
}

// configConflict 只把配置编辑的陈旧代次映射到 409，保留其他端点已有的 412。
type configConflict struct{ error }

// Unwrap 返回配置冲突包装的原始错误。
func (e *configConflict) Unwrap() error { return e.error }

// rejectSecretMarkers 检查任意深度的配置对象与数组，拒绝提交服务端的 secret 标记。
func rejectSecretMarkers(value any) error {
	switch value := value.(type) {
	case map[string]any:
		if _, ok := value[secret.RefKey]; ok {
			return invalid("secret references cannot be submitted")
		}
		if _, ok := secretMask(value); ok {
			return invalid("secret masks cannot be submitted")
		}
		for _, child := range value {
			if err := rejectSecretMarkers(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range value {
			if err := rejectSecretMarkers(child); err != nil {
				return err
			}
		}
	}
	return nil
}

// secretMask 识别只包含布尔型 $secret_set 的对象，同时返回标记值。
func secretMask(value any) (bool, bool) {
	switch object := value.(type) {
	case map[string]any:
		set, ok := object["$secret_set"].(bool)
		return set, ok && len(object) == 1
	case map[string]bool:
		set, ok := object["$secret_set"]
		return set, ok && len(object) == 1
	default:
		return false, false
	}
}

// decodeConfigObject 解码配置对象到 target，保持数字文本精度。
func decodeConfigObject(raw []byte, target *map[string]any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	return decoder.Decode(target)
}

// preserveSecrets 将省略的旧 secret 路径回填到 current，保留已提交的字段值。
func preserveSecrets(current, prior any) {
	switch current := current.(type) {
	case map[string]any:
		previous, _ := prior.(map[string]any)
		for key, old := range previous {
			next, present := current[key]
			if !present {
				if retained, ok := secretSubtree(old); ok {
					current[key] = retained
				}
				continue
			}
			preserveSecrets(next, old)
		}
	case []any:
		previous, _ := prior.([]any)
		for index, child := range current {
			if index < len(previous) {
				preserveSecrets(child, previous[index])
			}
		}
	}
}

// secretSubtree 只保留省略的秘密路径；整个数组省略时保留其原有行结构。
func secretSubtree(value any) (any, bool) {
	switch value := value.(type) {
	case map[string]any:
		if _, ok := value[secret.RefKey]; ok {
			return value, true
		}
		retained := make(map[string]any)
		for key, child := range value {
			if secret, ok := secretSubtree(child); ok {
				retained[key] = secret
			}
		}
		return retained, len(retained) != 0
	case []any:
		for _, child := range value {
			if _, ok := secretSubtree(child); ok {
				return value, true
			}
		}
	}
	return nil, false
}

// reveal 在组件锁内解析指定位置的 secret，按当前可编辑快照取值。
func (s *Service) reveal(ctx context.Context, id, path string) (string, error) {
	if s.codeConfig(id) != nil {
		return "", errCodeComponentConfig
	}
	unlock := s.lock(id)
	defer unlock()

	// 1. 在组件锁内选择当前可编辑的快照；存在 Pending 时优先取 Pending。
	if _, err := s.installed(ctx, id); err != nil {
		return "", err
	}
	_, snapshot, pending, err := s.configSnapshot(ctx, id)
	if err != nil {
		return "", err
	}
	if pending != nil {
		snapshot = pending.Config
	}

	// 2. 按秘密路径定位 JSON 值。数组下标单独占一段，~1 和 ~0 分别还原点号和波浪线。
	var value any
	decoder := json.NewDecoder(bytes.NewReader(snapshot))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	parts := strings.Split(path, ".")
	for index, part := range parts {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "."), "~0", "~")
		parts[index] = part

		switch current := value.(type) {
		case map[string]any:
			value = current[part]
		case []any:
			index, err := strconv.Atoi(part)
			if err != nil || index < 0 || index >= len(current) {
				return "", invalid("invalid secret path")
			}
			value = current[index]
		default:
			return "", invalid("invalid secret path")
		}
	}

	// 3. 开发组件允许返回 Schema 声明位置的明文；声明中的通配段可匹配对应位置。
	if _, development := s.opt.Development[id]; development {
		schema, _, _, err := s.configResources(ctx, id)
		if err != nil {
			return "", err
		}
		if len(schema) > 0 {
			parsed, _ := configschema.Parse(schema)
			for _, declared := range parsed.SecretPaths() {
				if len(declared) != len(parts) {
					continue
				}
				match := true
				for index, part := range declared {
					if part != "*" && part != parts[index] {
						match = false
						break
					}
				}
				if match {
					text, ok := value.(string)
					if ok {
						return text, nil
					}
				}
			}
		}
	}

	// 4. 其余值须为秘密引用，按组件和引用读取秘密存储中的值。
	reference, ok := value.(map[string]any)
	if !ok {
		return "", invalid("path does not contain a secret")
	}
	ref, ok := reference[secret.RefKey].(string)
	if !ok {
		return "", invalid("path does not contain a secret")
	}

	stored, err := s.opt.Store.Component.GetSecret(ctx, id, ref)
	return string(stored.Value), err
}

// optionRoutes 注册配置选项查询与解析，按字段声明选择选项源。
func (s *Service) optionRoutes(mux *http.ServeMux) {
	for _, method := range []string{"GET", "POST"} {
		suffix := ""
		if method == "POST" {
			suffix = "/resolve"
		}

		mux.HandleFunc(method+" /api/v2/plugins/{id}/config/options"+suffix, func(w http.ResponseWriter, r *http.Request) {
			id := r.PathValue("id")
			if _, err := s.installed(r.Context(), id); err != nil {
				respond(w, nil, err)
				return
			}

			path, q, err := s.optionQuery(r)
			if err != nil {
				respond(w, nil, err)
				return
			}
			result, err := s.opt.Options.Query(r.Context(), id, options.ConfigSchema, path, q)
			respond(w, resolveOptionsPage(r, q, result), err)
		})

		mux.HandleFunc(method+" /api/v2/adapters/{adapter_id}/instances/{instance_id}/options"+suffix, func(w http.ResponseWriter, r *http.Request) {
			adapterID := r.PathValue("adapter_id")
			id, err := s.adapterPackage(r.Context(), adapterID)
			if err != nil {
				respond(w, nil, err)
				return
			}
			if _, found := s.opt.Settings.Settings().Adapters[adapterID].Instances[r.PathValue("instance_id")]; !found {
				respond(w, nil, &validate.Error{Code: pb.ErrorCode_ERROR_CODE_NOT_FOUND, Message: "adapter instance not found"})
				return
			}

			path, q, err := s.optionQuery(r)
			if err != nil {
				respond(w, nil, err)
				return
			}
			result, err := s.opt.Options.Query(r.Context(), id, options.AdapterInstanceSchema, path, q)
			respond(w, resolveOptionsPage(r, q, result), err)
		})

		mux.HandleFunc(method+" /api/v2/core/options/{source}"+suffix, func(w http.ResponseWriter, r *http.Request) {
			_, q, err := s.optionQuery(r)
			if err != nil {
				respond(w, nil, err)
				return
			}

			filter := make(map[string]string)
			for key, values := range r.URL.Query() {
				if strings.HasPrefix(key, "filter[") && strings.HasSuffix(key, "]") {
					filter[strings.TrimSuffix(strings.TrimPrefix(key, "filter["), "]")] = values[0]
				}
			}

			result, err := s.opt.Options.QueryBuiltin(r.Context(), r.PathValue("source"), filter, q)
			respond(w, resolveOptionsPage(r, q, result), err)
		})
	}
}

// optionQuery 解析选项字段路径、搜索条件与语言偏好，支持 GET 查询和 POST 解析。
func (s *Service) optionQuery(r *http.Request) (string, options.Query, error) {
	q := options.Query{Search: r.URL.Query().Get("q"), Locale: s.opt.Settings.Settings().DefaultLocale}
	if tags, _, err := language.ParseAcceptLanguage(r.Header.Get("Accept-Language")); err == nil && len(tags) > 0 {
		q.Locale = tags[0].String()
	}
	path := r.URL.Query().Get("path")
	if r.Method == http.MethodPost {
		var request struct {
			Path   string   `json:"path"`
			Values []string `json:"values"`
		}
		if err := decode(r, &request); err != nil {
			return "", q, err
		}
		path, q.Values = request.Path, request.Values
	}
	return path, q, nil
}

// resolveOptionsPage 保留空 resolve 的空集合语义；Service 的空 Values 默认表示列出。
func resolveOptionsPage(r *http.Request, q options.Query, page options.Page) options.Page {
	if r.Method == http.MethodPost && len(q.Values) == 0 {
		return options.Page{Options: []options.Option{}}
	}
	return page
}

// writeDevelopmentConfig 校验开发组件配置并写入编辑文件，保留未被替换的 secret。
func (s *Service) writeDevelopmentConfig(ctx context.Context, id, active string, schema, previous, candidate []byte, patch bool, revision *uint64) (*pendingConfig, error) {
	// 1. 复用实例秘密保留规则，校验完成后才替换开发编辑文件。
	var current, prior map[string]any
	if err := decodeConfigObject(candidate, &current); err != nil {
		return nil, err
	}
	if err := decodeConfigObject(previous, &prior); err != nil {
		return nil, err
	}
	declaration := schema
	if len(declaration) == 0 {
		declaration = []byte("{}")
	}
	parsed, _ := configschema.Parse(declaration)
	for _, path := range parsed.SecretPaths() {
		preserveInstanceSecret(current, prior, path)
	}
	candidate, err := json.Marshal(current)
	if err != nil {
		return nil, err
	}
	if patch {
		candidate, err = config.MergePatch(previous, candidate)
		if err != nil {
			return nil, err
		}
		if err := decodeConfigObject(candidate, &current); err != nil {
			return nil, err
		}
	}
	parsed.Complete(current)
	if err := parsed.Validate(current); err != nil {
		return nil, err
	}
	candidate, err = json.Marshal(current)
	if err != nil {
		return nil, err
	}
	if revision != nil {
		saved, err := s.configurations().ReplaceRevision(ctx, id, active, *revision, candidate)
		if err != nil {
			return nil, err
		}
		operation, err := s.applyConfigLocked(ctx, id, configApplyRequest{OperationID: "config-" + rand.Text(), BaseGeneration: active, BaseRevision: *revision})
		if err != nil {
			return nil, err
		}
		result, err := s.configApplyResult(ctx, operation)
		if err != nil {
			return nil, err
		}
		redacted, err := s.redactConfig(ctx, active, schema, candidate)
		return &pendingConfig{BaseGeneration: active, BaseRevision: saved.BaseRevision, Config: redacted, Operation: &result}, err
	}
	name := filepath.Join(filepath.Dir(s.opt.Packages), "plugins", id, config.SnapshotFile)
	if err := replaceDevelopmentConfig(name, candidate); err != nil {
		return nil, err
	}

	// 2. 重启失败保留已保存文件并返回完整错误，调用方可修订后再次重启。
	if err := s.opt.RestartDevelopment(ctx, id); err != nil {
		return nil, err
	}
	redacted, err := s.redactConfig(ctx, active, schema, candidate)
	return &pendingConfig{BaseGeneration: active, Config: redacted}, err
}

// replaceDevelopmentConfig 写入并同步临时文件后替换开发配置，失败时清理暂存文件。
func replaceDevelopmentConfig(name string, content []byte) (err error) {
	temporary, err := os.CreateTemp(filepath.Dir(name), ".config-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(temporary.Name()))
		}
	}()
	_, writeErr := temporary.Write(content)
	if writeErr == nil {
		writeErr = temporary.Sync()
	}
	if err := errors.Join(writeErr, temporary.Close()); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), name)
}
