// Package apply 提供组件配置的草稿编辑、生效与恢复。
package apply

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/config"
	"github.com/AlonaBot/AlonaBot/internal/core/host"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/secret"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
)

type pendingConfig struct {
	BaseGeneration string          `json:"base_generation"`
	BaseRevision   uint64          `json:"base_revision"`
	Operation      *Result         `json:"operation,omitempty"`
	Config         json.RawMessage `json:"config"`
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

// Configurations 创建绑定 Core 状态库与数据目录的配置服务。
func (s *Editor) Configurations() *config.Service {
	return config.New(s.Store.Component, filepath.Dir(s.PackageDir))
}

// Schema 读取组件的可选配置声明，静态 WebUI 没有配置。
func (s *Editor) Schema(ctx context.Context, id string) (json.RawMessage, error) {
	in, err := s.Catalog.Installed(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Role == component.RoleWebUI && in.Entrypoint == "" {
		return nil, problem.Invalid("webui has no config")
	}

	var raw json.RawMessage
	if in.Source == component.DevelopmentSource {
		raw, _, err = s.Projection.DevelopmentConfig(id)
		if err != nil {
			return nil, err
		}
	}
	return s.configSchema(in, raw)
}

// configSchema 读取可选的安装包声明，开发组件可复用随翻译取得的声明。
func (s *Editor) configSchema(in component.Install, raw json.RawMessage) (json.RawMessage, error) {
	var err error
	if in.Source != component.DevelopmentSource {
		raw, err = os.ReadFile(filepath.Join(s.Catalog.Directory(in), "plugin_config_schema.json"))
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	parsed, problems := configschema.Parse(raw)
	if len(problems) != 0 {
		return nil, problem.Invalid(fmt.Sprintf("invalid config schema: %v", problems))
	}
	return parsed.Canonical(), nil
}

// ErrCodeComponentConfig 表示管理端只允许查看宿主登记的配置。
var ErrCodeComponentConfig = problem.Precondition("component configuration is supplied by code")

// readVersions 在包管理锁内读取 Active 与有效 Pending，写入时优先编辑 Pending。
func (s *Editor) readVersions(ctx context.Context, id string) (active string, snapshot []byte, pending *pendingConfig, err error) {
	active, err = s.Store.Component.Active(ctx, id)
	if err != nil {
		return
	}
	if raw := s.CodeConfig(id); raw != nil {
		return active, raw, nil, nil
	}
	snapshot = []byte("{}")
	if active != "" {
		var stored string
		stored, err = s.Store.Component.EffectiveGenerationConfig(ctx, active)
		if err != nil {
			return
		}
		snapshot = []byte(stored)
	}
	stored, found, err := s.Configurations().Pending(ctx, id)
	if err != nil {
		return
	}
	if found {
		pending = &pendingConfig{BaseGeneration: stored.BaseGeneration, BaseRevision: stored.BaseRevision, Config: stored.ConfigJSON}
	}
	return
}

// ReadConfig 在组件锁内读取配置声明与有效配置，并遮盖 secret。
func (s *Editor) ReadConfig(ctx context.Context, id string) (pluginConfig, error) {
	unlock := s.Locks.Lock(id)
	defer unlock()

	// 1. 在同一组件锁下读取配置声明和 Active、Pending 快照。
	schema, err := s.Schema(ctx, id)
	if err != nil {
		return pluginConfig{}, err
	}
	active, snapshot, pending, err := s.readVersions(ctx, id)
	if err != nil {
		return pluginConfig{}, err
	}

	// 2. 校正记录可能早于当前配置声明，读取时按两代秘密路径重新遮盖原值。
	current, err := s.Store.Component.CurrentConfig(ctx, id)
	if err != nil {
		return pluginConfig{}, err
	}
	corrections := []configschema.Correction{}
	if active != "" && s.CodeConfig(id) == nil {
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
func (s *Editor) redactConfig(ctx context.Context, active string, schema, snapshot []byte, corrections []configschema.Correction) ([]byte, error) {
	// 1. 先用秘密存储的规则隐藏快照中的秘密引用。
	redacted, err := secret.New(s.Store.Component).Redact(snapshot)
	if err != nil {
		return nil, err
	}

	// 2. 合并 Schema 和 Active 代次的秘密路径，旧代次中的路径也须遮盖。
	var value map[string]any
	if err := DecodeConfigObject(redacted, &value); err != nil {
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
		kept, err := s.Store.Component.EffectiveGenerationSecretPaths(ctx, active)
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
		RedactSecretPath(value, path)
	}
	return json.Marshal(value)
}

// WriteConfig 在组件锁内写入完整配置或补丁，保留基线修订号校验。
func (s *Editor) WriteConfig(ctx context.Context, id string, base *string, raw []byte, patch bool, revision *uint64) (*pendingConfig, error) {
	unlock := s.Locks.Lock(id)
	defer unlock()
	if err := s.ReconcileBeforeWrite(ctx, id); err != nil {
		return nil, err
	}
	return s.WriteConfigLocked(ctx, id, base, raw, patch, revision)
}

// WriteConfigLocked 由配置写入与重载入口在同一包锁内调用。
func (s *Editor) WriteConfigLocked(ctx context.Context, id string, base *string, raw []byte, patch bool, revision *uint64) (*pendingConfig, error) {
	if s.CodeConfig(id) != nil {
		return nil, ErrCodeComponentConfig
	}
	schema, err := s.Schema(ctx, id)
	if err != nil {
		return nil, err
	}
	active, previous, pending, err := s.readVersions(ctx, id)
	if err != nil {
		return nil, err
	}
	currentRevision, err := s.Store.Component.CurrentConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	if revision != nil && *revision != currentRevision.Revision {
		return nil, &Conflict{problem.Precondition("base revision is not the current active configuration")}
	}
	if base != nil && *base != active {
		return nil, &Conflict{problem.Precondition("base generation is not the current active generation")}
	}
	if pending != nil {
		previous = pending.Config
	}

	// 1. 导入也走同一秘密抽取路径，磁盘文件中的明文不会直接进入 Pending。
	if base == nil && raw == nil {
		if _, development := s.Development[id]; development {
			raw, err = os.ReadFile(filepath.Join(filepath.Dir(s.PackageDir), "plugins", id, config.SnapshotFile))
			if errors.Is(err, os.ErrNotExist) {
				raw, err = previous, nil
			}
		} else {
			raw, err = s.Configurations().Snapshot(ctx, id)
		}
		if err != nil {
			return nil, err
		}
	}
	candidate, err := config.Canonical(raw)
	if err != nil {
		return nil, err
	}
	if _, development := s.Development[id]; base == nil && !development {
		// Core 导出的文件带秘密引用；按所属插件解析后沿用明文提交校验。
		candidate, err = secret.New(s.Store.Component).Resolve(ctx, id, candidate)
		if err != nil {
			return nil, err
		}
	}
	var submitted any
	if err := json.Unmarshal(candidate, &submitted); err != nil {
		return nil, err
	}
	if err := RejectSecretMarkers(submitted); err != nil {
		return nil, err
	}
	if _, development := s.Development[id]; development {
		if base == nil {
			redacted, err := s.redactConfig(ctx, active, schema, candidate, nil)
			return &pendingConfig{BaseGeneration: active, Config: redacted}, err
		}
		return s.writeDevelopmentConfig(ctx, id, active, schema, previous, candidate, patch, revision)
	}
	secrets := secret.New(s.Store.Component)
	var paths []string
	if active != "" {
		paths, err = s.Store.Component.EffectiveGenerationSecretPaths(ctx, active)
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
	if err := DecodeConfigObject(candidate, &current); err != nil {
		return nil, err
	}
	if err := DecodeConfigObject(previous, &prior); err != nil {
		return nil, err
	}
	// 没有配置声明的组件无从区分模板，直接回填。
	if parsed, _ := configschema.Parse(schema); parsed != nil {
		OmitReplacedTemplates(current, prior, parsed.Fields())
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
		saved, err = s.Configurations().Replace(ctx, id, active, snapshot)
	} else {
		saved, err = s.Configurations().ReplaceRevision(ctx, id, active, *revision, snapshot)
	}
	if err != nil {
		var detail *validate.Error
		if errors.As(err, &detail) && detail.Code == pb.ErrorCode_ERROR_CODE_FAILED_PRECONDITION {
			return nil, &Conflict{err}
		}
		return nil, err
	}
	// 与读取配置同样遮盖，调用方才能逐值比较保存结果；空秘密也写成掩码。
	redacted, err := s.redactConfig(ctx, active, schema, saved.ConfigJSON, nil)
	return &pendingConfig{BaseGeneration: saved.BaseGeneration, BaseRevision: saved.BaseRevision, Config: redacted}, err
}

// Conflict 只把配置编辑的陈旧代次映射到 409，保留其他端点已有的 412。
type Conflict struct{ error }

// Unwrap 返回配置冲突包装的原始错误。
func (e *Conflict) Unwrap() error { return e.error }

// RejectSecretMarkers 检查任意深度的配置对象与数组，拒绝提交服务端的 secret 标记。
func RejectSecretMarkers(value any) error {
	switch value := value.(type) {
	case map[string]any:
		if _, ok := value[secret.RefKey]; ok {
			return problem.Invalid("secret references cannot be submitted")
		}
		if _, ok := secretMask(value); ok {
			return problem.Invalid("secret masks cannot be submitted")
		}
		for _, child := range value {
			if err := RejectSecretMarkers(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range value {
			if err := RejectSecretMarkers(child); err != nil {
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

// DecodeConfigObject 解码配置对象到 target，保持数字文本精度。
func DecodeConfigObject(raw []byte, target *map[string]any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	return decoder.Decode(target)
}

// OmitReplacedTemplates 从 prior 中删除同一位置已换成其他模板的旧内容。
// 秘密按位置回填，留下旧模板会让一行同时出现两个模板，插件无法启动。
func OmitReplacedTemplates(current, prior map[string]any, fields []*configschema.Field) {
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
		OmitReplacedTemplates(next, old, fields)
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

// Reveal 在组件锁内解析指定位置的 secret，按当前可编辑快照取值。
func (s *Editor) Reveal(ctx context.Context, id, path string) (string, error) {
	if s.CodeConfig(id) != nil {
		return "", ErrCodeComponentConfig
	}
	unlock := s.Locks.Lock(id)
	defer unlock()

	// 1. 在组件锁内选择当前可编辑的快照；存在 Pending 时优先取 Pending。
	if _, err := s.Catalog.Installed(ctx, id); err != nil {
		return "", err
	}
	_, snapshot, pending, err := s.readVersions(ctx, id)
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
	value, parts, err := SecretAt(value, path)
	if err != nil {
		return "", err
	}

	// 3. 开发组件允许返回 Schema 声明位置的明文；声明中的通配段可匹配对应位置。
	if _, development := s.Development[id]; development {
		schema, err := s.Schema(ctx, id)
		if err != nil {
			return "", err
		}
		if len(schema) > 0 {
			parsed, _ := configschema.Parse(schema)
			if text, ok := value.(string); ok && DeclaresSecret(parsed, parts) {
				return text, nil
			}
		}
	}

	// 4. 其余值须为秘密引用，按组件和引用读取秘密存储中的值。
	reference, ok := value.(map[string]any)
	if !ok {
		return "", problem.Invalid("path does not contain a secret")
	}
	ref, ok := reference[secret.RefKey].(string)
	if !ok {
		return "", problem.Invalid("path does not contain a secret")
	}

	stored, err := s.Store.Component.GetSecret(ctx, id, ref)
	return string(stored.Value), err
}

// preparePlainConfig 在数组替换前按模板和位置保留省略的秘密，再补齐并校验完整配置。
func preparePlainConfig(schema, previous, candidate []byte, patch bool) ([]byte, error) {
	var current, prior map[string]any
	if err := DecodeConfigObject(candidate, &current); err != nil {
		return nil, err
	}
	if err := DecodeConfigObject(previous, &prior); err != nil {
		return nil, err
	}
	declaration := schema
	if len(declaration) == 0 {
		declaration = []byte("{}")
	}
	parsed, _ := configschema.Parse(declaration)
	OmitReplacedTemplates(current, prior, parsed.Fields())
	for _, path := range parsed.SecretPaths() {
		PreserveInstanceSecret(current, prior, path)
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
		if err := DecodeConfigObject(candidate, &current); err != nil {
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
func (s *Editor) writeDevelopmentConfig(ctx context.Context, id, active string, schema, previous, candidate []byte, patch bool, revision *uint64) (*pendingConfig, error) {
	// 1. 复用实例秘密保留规则，校验完成后才替换开发编辑文件。
	candidate, err := preparePlainConfig(schema, previous, candidate, patch)
	if err != nil {
		return nil, err
	}
	if revision != nil {
		saved, err := s.Configurations().ReplaceRevision(ctx, id, active, *revision, candidate)
		if err != nil {
			return nil, err
		}
		operation, err := s.applyConfigLocked(ctx, id, Request{OperationID: "config-" + rand.Text(), BaseGeneration: active, BaseRevision: *revision})
		if err != nil {
			return nil, err
		}
		result, err := s.ReadResult(ctx, operation)
		if err != nil {
			return nil, err
		}
		redacted, err := s.redactConfig(ctx, active, schema, candidate, nil)
		return &pendingConfig{BaseGeneration: active, BaseRevision: saved.BaseRevision, Config: redacted, Operation: &result}, err
	}
	name := filepath.Join(filepath.Dir(s.PackageDir), "plugins", id, config.SnapshotFile)
	if err := ReplaceDevelopmentConfig(name, candidate); err != nil {
		return nil, err
	}

	// 2. 重启失败保留已保存文件并返回完整错误，调用方可修订后再次重启。
	if err := s.RestartDevelopment(ctx, id); err != nil {
		return nil, err
	}
	redacted, err := s.redactConfig(ctx, active, schema, candidate, nil)
	return &pendingConfig{BaseGeneration: active, Config: redacted}, err
}

// ReplaceDevelopmentConfig 写入并同步临时文件后替换开发配置，失败时清理暂存文件。
func ReplaceDevelopmentConfig(name string, content []byte) (err error) {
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
