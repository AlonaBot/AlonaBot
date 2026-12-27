package manage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/adminapi"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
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
	ActiveGeneration string                    `json:"active_generation"`
	ActiveRevision   uint64                    `json:"active_revision"`
	Active           json.RawMessage           `json:"active"`
	Pending          *pendingConfig            `json:"pending"`
	Schema           json.RawMessage           `json:"schema"`
	Corrections      []configschema.Correction `json:"corrections"`
	Unknown          []string                  `json:"unknown"`
}

// configurations 创建绑定 Core 状态库与数据目录的配置服务。
func (s *Service) configurations() *config.Service {
	return config.New(s.opt.Store.Component, filepath.Dir(s.opt.Packages))
}

// configRoutes 注册配置读取、编辑和应用入口。
func (s *Service) configRoutes(mux *http.ServeMux) {
	s.configApplyRoutes(mux)

	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/config", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.readConfig(r.Context(), r.PathValue("id"))
		respondCached(w, r, result, err)
	})
	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/{id}/i18n", s.pluginTranslations)
	mux.HandleFunc("GET "+adminapi.Prefix+"/plugins/resources", s.pluginResources)

	mux.HandleFunc("POST "+adminapi.Prefix+"/plugins/{id}/config/prune", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.pruneConfig(r.Context(), r.PathValue("id"))
		respond(w, result, err)
	})

	for _, method := range []string{"PUT", "PATCH"} {
		mux.HandleFunc(method+" "+adminapi.Prefix+"/plugins/{id}/config/pending", func(w http.ResponseWriter, r *http.Request) {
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

	mux.HandleFunc("DELETE "+adminapi.Prefix+"/plugins/{id}/config/pending", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		unlock := s.lock(id)
		defer unlock()
		if s.opt.Components.CodeConfig(id) != nil {
			respond(w, nil, errCodeComponentConfig)
			return
		}
		_, err := s.installed(r.Context(), id)
		if err == nil {
			err = s.configurations().Discard(r.Context(), id)
		}
		respond(w, struct{}{}, err)
	})

	mux.HandleFunc("POST "+adminapi.Prefix+"/plugins/{id}/reload", func(w http.ResponseWriter, r *http.Request) {
		respond(w, struct{}{}, s.Reload(r.Context(), r.PathValue("id"), false))
	})
	mux.HandleFunc("POST "+adminapi.Prefix+"/plugins/{id}/config/import", func(w http.ResponseWriter, r *http.Request) {
		result, err := s.writeConfig(r.Context(), r.PathValue("id"), nil, nil, false, nil)
		respond(w, result, err)
	})
}

// configResources 读取组件的可选配置声明，静态 WebUI 没有配置。
func (s *Service) configResources(ctx context.Context, id string) (json.RawMessage, error) {
	in, err := s.installed(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Role == component.RoleWebUI && in.Entrypoint == "" {
		return nil, invalid("webui has no config")
	}

	var raw json.RawMessage
	if in.Source == component.DevelopmentSource {
		raw, _, err = s.opt.Components.DevelopmentConfig(id)
		if err != nil {
			return nil, err
		}
	}
	return s.configSchema(in, raw)
}

// configSchema 读取可选的安装包声明，开发组件可复用随翻译取得的声明。
func (s *Service) configSchema(in component.Install, raw json.RawMessage) (json.RawMessage, error) {
	var err error
	if in.Source != component.DevelopmentSource {
		raw, err = os.ReadFile(filepath.Join(s.directory(in), "plugin_config_schema.json"))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	parsed, problems := configschema.Parse(raw)
	if len(problems) != 0 {
		return nil, invalid(fmt.Sprintf("invalid config schema: %v", problems))
	}
	return parsed.Canonical(), nil
}

// pluginTranslations 按请求语言返回单个组件的翻译。
func (s *Service) pluginTranslations(w http.ResponseWriter, r *http.Request) {
	raw, err := s.readTranslations(r.Context(), r.PathValue("id"), r.Header.Get("Accept-Language"))
	if err != nil {
		respond(w, nil, err)
		return
	}
	w.Header().Add("Vary", "Accept-Language")
	serveCachedJSON(w, r, raw)
}

// readTranslations 在组件锁内读取同一版本的文案，静态 WebUI 也可独立提供翻译。
func (s *Service) readTranslations(ctx context.Context, id, acceptLanguage string) ([]byte, error) {
	// 1. 开发组件沿用当前发布的内存资源，安装组件读取对应版本目录。
	unlock := s.lock(id)
	defer unlock()
	in, err := s.installed(ctx, id)
	if err != nil {
		return nil, err
	}
	_, files, err := s.translationFiles(in)
	if err != nil {
		return nil, err
	}

	// 2. 同语种有多个候选时按文件名字典序选择。
	locales := make([]string, 0, len(files))
	for name := range files {
		locales = append(locales, strings.TrimSuffix(name, ".json"))
	}
	slices.Sort(locales)
	tags, _, _ := language.ParseAcceptLanguage(acceptLanguage)
	locale := matchLocale(locales, tags)

	// 3. 先解码英文，再用选中语言逐键覆盖消息、整体替换配置译文。
	var text struct {
		Config   json.RawMessage   `json:"config"`
		Messages map[string]string `json:"messages"`
	}
	text.Config = json.RawMessage(`{}`)
	text.Messages = make(map[string]string)
	for _, tag := range slices.Compact([]string{"en-US", locale}) {
		name := tag + ".json"
		if content, ok := files[name]; ok {
			if err := json.Unmarshal(content, &text); err != nil {
				return nil, fmt.Errorf("read translations %s: %w", name, err)
			}
		}
	}
	return json.Marshal(struct {
		Locale   string            `json:"locale"`
		Config   json.RawMessage   `json:"config"`
		Messages map[string]string `json:"messages"`
	}{locale, text.Config, text.Messages})
}

// errCodeComponentConfig 表示管理端只允许查看宿主登记的配置。
var errCodeComponentConfig = precondition("component configuration is supplied by code")

// configSnapshot 在包管理锁内读取 Active 与有效 Pending，写入时优先编辑 Pending。
func (s *Service) configSnapshot(ctx context.Context, id string) (active string, snapshot []byte, pending *pendingConfig, err error) {
	active, err = s.opt.Store.Component.Active(ctx, id)
	if err != nil {
		return
	}
	if raw := s.opt.Components.CodeConfig(id); raw != nil {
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
	schema, err := s.configResources(ctx, id)
	if err != nil {
		return pluginConfig{}, err
	}
	active, snapshot, pending, err := s.configSnapshot(ctx, id)
	if err != nil {
		return pluginConfig{}, err
	}

	// 2. 校正记录可能早于当前配置声明，读取时按两代秘密路径重新遮盖原值。
	current, err := s.opt.Store.Component.CurrentConfig(ctx, id)
	if err != nil {
		return pluginConfig{}, err
	}
	corrections := []configschema.Correction{}
	if active != "" && s.opt.Components.CodeConfig(id) == nil {
		if err := json.Unmarshal([]byte(current.Corrections), &corrections); err != nil {
			return pluginConfig{}, err
		}
	}

	// 3. 遮盖两份快照，只列出 Active 中未知字段的路径。
	redacted, err := s.redactConfig(ctx, active, schema, snapshot, corrections)
	if err != nil {
		return pluginConfig{}, err
	}
	if pending != nil {
		pending.Config, err = s.redactConfig(ctx, active, schema, pending.Config, nil)
		if err != nil {
			return pluginConfig{}, err
		}
	}

	_, unknown, err := unknownConfig(schema, snapshot, false)
	if err != nil {
		return pluginConfig{}, err
	}
	return pluginConfig{ActiveRevision: current.Revision, ActiveGeneration: active, Active: redacted, Pending: pending, Schema: schema, Corrections: corrections, Unknown: unknown}, nil
}

// redactConfig 遮盖快照中的引用和明文，并就地移除涉及秘密的校正原值。
// 尚无生效代次时返回补齐缺省值的配置，不改动已保存的内容。
func (s *Service) redactConfig(ctx context.Context, active string, schema, snapshot []byte, corrections []configschema.Correction) ([]byte, error) {
	// 1. 先用秘密存储的规则隐藏快照中的秘密引用。
	redacted, err := secret.New(s.opt.Store.Component).Redact(snapshot)
	if err != nil {
		return nil, err
	}

	// 2. 合并 Schema 和 Active 代次的秘密路径，旧代次中的路径也须遮盖。
	var value map[string]any
	if err := decodeConfigObject(redacted, &value); err != nil {
		return nil, err
	}
	var paths [][]string
	if len(schema) != 0 {
		parsed, _ := configschema.Parse(schema) // configResources 已校验安装包中的声明。
		paths = parsed.SecretPaths()
		if active == "" {
			parsed.Complete(value)
		}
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
	slices.SortFunc(paths, slices.Compare[[]string])
	paths = slices.CompactFunc(paths, slices.Equal)
	for i := range corrections {
		host.RedactConfigCorrection(&corrections[i], paths)
	}
	for _, path := range paths {
		redactSecretPath(value, path)
	}
	return json.Marshal(value)
}

// writeConfig 在组件锁内写入完整配置或补丁，保留基线修订号校验。
func (s *Service) writeConfig(ctx context.Context, id string, base *string, raw []byte, patch bool, revision *uint64) (*pendingConfig, error) {
	unlock := s.lock(id)
	defer unlock()
	if err := s.reconcileBeforeConfigWrite(ctx, id); err != nil {
		return nil, err
	}
	return s.writeConfigLocked(ctx, id, base, raw, patch, revision)
}

// writeConfigLocked 由配置写入与重载入口在同一包锁内调用。
func (s *Service) writeConfigLocked(ctx context.Context, id string, base *string, raw []byte, patch bool, revision *uint64) (*pendingConfig, error) {
	if s.opt.Components.CodeConfig(id) != nil {
		return nil, errCodeComponentConfig
	}
	schema, err := s.configResources(ctx, id)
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
			redacted, err := s.redactConfig(ctx, active, schema, candidate, nil)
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
	// 没有配置声明的组件无从区分模板，直接回填。
	if parsed, _ := configschema.Parse(schema); parsed != nil {
		omitReplacedTemplates(current, prior, parsed.Fields())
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
	// 与读取配置同样遮盖，调用方才能逐值比较保存结果；空秘密也写成掩码。
	redacted, err := s.redactConfig(ctx, active, schema, saved.ConfigJSON, nil)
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

// omitReplacedTemplates 从 prior 中删除同一位置已换成其他模板的旧内容。
// 秘密按位置回填，留下旧模板会让一行同时出现两个模板，插件无法启动。
func omitReplacedTemplates(current, prior map[string]any, fields []*configschema.Field) {
	for _, field := range fields {
		next, old := current[field.Name()], prior[field.Name()]
		switch field.Type() {
		case configschema.TypeObject:
			omitReplacedFields(next, old, field.Items())
		case configschema.TypeTemplate:
			omitReplacedTemplate(next, old, field)
		case configschema.TypeList, configschema.TypeTemplateList:
			rows, _ := next.([]any)
			previous, _ := old.([]any)
			for index := range min(len(rows), len(previous)) {
				if field.Type() == configschema.TypeList {
					omitReplacedFields(rows[index], previous[index], field.Items())
				} else {
					omitReplacedTemplate(rows[index], previous[index], field)
				}
			}
		}
	}
}

// omitReplacedFields 只在新旧值都是对象时继续检查子字段。
func omitReplacedFields(current, prior any, fields []*configschema.Field) {
	next, submitted := current.(map[string]any)
	old, saved := prior.(map[string]any)
	if submitted && saved {
		omitReplacedTemplates(next, old, fields)
	}
}

// omitReplacedTemplate 保留 current 选用的模板并检查其子字段；current 未选模板时不改动 prior。
func omitReplacedTemplate(current, prior any, field *configschema.Field) {
	next, _ := current.(map[string]any)
	old, _ := prior.(map[string]any)
	if len(next) == 0 {
		return
	}
	for name := range old {
		if chosen, ok := next[name]; ok {
			omitReplacedFields(chosen, old[name], field.TemplateItems(name))
		} else {
			delete(old, name)
		}
	}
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
	if s.opt.Components.CodeConfig(id) != nil {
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

	// 2. 按秘密路径定位 JSON 值。
	var value any
	decoder := json.NewDecoder(bytes.NewReader(snapshot))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	value, parts, err := secretAt(value, path)
	if err != nil {
		return "", err
	}

	// 3. 开发组件允许返回 Schema 声明位置的明文；声明中的通配段可匹配对应位置。
	if _, development := s.opt.Development[id]; development {
		schema, err := s.configResources(ctx, id)
		if err != nil {
			return "", err
		}
		if len(schema) > 0 {
			parsed, _ := configschema.Parse(schema)
			if text, ok := value.(string); ok && declaresSecret(parsed, parts) {
				return text, nil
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

		mux.HandleFunc(method+" "+adminapi.Prefix+"/plugins/{id}/config/options"+suffix, func(w http.ResponseWriter, r *http.Request) {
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

		mux.HandleFunc(method+" "+adminapi.Prefix+"/instances/{id}/options"+suffix, func(w http.ResponseWriter, r *http.Request) {
			id, _, err := s.instanceConfigOwner(r.Context(), r.PathValue("id"))
			if err != nil {
				respond(w, nil, err)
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

		mux.HandleFunc(method+" "+adminapi.Prefix+"/core/options/{source}"+suffix, func(w http.ResponseWriter, r *http.Request) {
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

// preparePlainConfig 在数组替换前按模板和位置保留省略的秘密，再补齐并校验完整配置。
func preparePlainConfig(schema, previous, candidate []byte, patch bool) ([]byte, error) {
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
	omitReplacedTemplates(current, prior, parsed.Fields())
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
	return json.Marshal(current)
}

// writeDevelopmentConfig 校验开发组件配置并写入编辑文件，保留未被替换的 secret。
func (s *Service) writeDevelopmentConfig(ctx context.Context, id, active string, schema, previous, candidate []byte, patch bool, revision *uint64) (*pendingConfig, error) {
	// 1. 复用实例秘密保留规则，校验完成后才替换开发编辑文件。
	candidate, err := preparePlainConfig(schema, previous, candidate, patch)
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
		redacted, err := s.redactConfig(ctx, active, schema, candidate, nil)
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
	redacted, err := s.redactConfig(ctx, active, schema, candidate, nil)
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

// installedTranslations 读取安装包的语言文件，缺少翻译目录时沿用源文案。
func installedTranslations(directory string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	entries, err := os.ReadDir(filepath.Join(directory, "i18n"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		content, err := os.ReadFile(filepath.Join(directory, "i18n", entry.Name()))
		if err != nil {
			return nil, err
		}
		files[entry.Name()] = content
	}
	return files, nil
}
