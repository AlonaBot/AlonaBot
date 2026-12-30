package componentresources

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"runtime/debug"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"go.yaml.in/yaml/v3"
)

const (
	// ManifestFile 保存工程清单的固定名称。
	ManifestFile = "plugin.yaml"
	// PluginSchemaFile 保存组件配置 Schema 的固定名称。
	PluginSchemaFile = "plugin_config_schema.json"
	// AdapterSchemaFile 保存账号配置 Schema 的固定名称。
	AdapterSchemaFile = "adapter_config_schema.json"
	// I18nDirectory 保存翻译文件的工程子目录名称。
	I18nDirectory = "i18n"
	// AssetsDirectory 保存资源在包目录中的固定子目录名称。
	AssetsDirectory = "assets"
	metadataVersion = "0.0.0"
)

// Metadata 保留普通构建的组件声明和读取错误。
type Metadata struct {
	ID, Name, Version                   string
	ConfigSchema, PluginSchema, Project []byte
	I18n, Assets, PageRoot              fs.FS
	Err                                 error
	implicit                            bool // 仅省略构造参数时才查找包声明，显式零值也有优先权。
}

// Declaration 从构造参数保存普通构建资源，错误留到启动时报告。
func Declaration[T any](values []T, read func(T) Metadata) (Metadata, error) {
	switch len(values) {
	case 0:
		return Metadata{implicit: true}, nil
	case 1:
		m := read(values[0])
		m.ConfigSchema = bytes.Clone(m.ConfigSchema)
		return m, nil
	default:
		return Metadata{}, errors.New("component accepts at most one Metadata value")
	}
}

// BindingFor 优先使用 CLI 绑定，插件省略构造参数时才读取入口包的编译资源。
func (m Metadata) BindingFor(entry string, role manifest.Role, platform string) (Binding, error) {
	if binding, found := Lookup(entry); found {
		return binding, nil
	}
	if !StandaloneBuild && m.implicit && role == manifest.RolePlugin {
		if load, ok := embeddedPlugins.Load(entry); ok {
			return load.(func() (Binding, error))()
		}
	}
	return m.ordinaryBinding(entry, role, platform)
}

// ordinaryBinding 将普通 Go 构建的组件声明转换为启动资源。
func (m Metadata) ordinaryBinding(entry string, role manifest.Role, platform string) (Binding, error) {
	// 1. 在普通构建中补齐身份，再按工程清单规则校验。
	source := entry
	if source == "main" {
		if build, ok := debug.ReadBuildInfo(); ok && build.Main.Path != "" {
			source = build.Main.Path
		} else if m.ID == "" && role == manifest.RolePlugin {
			return Binding{}, errors.Join(m.Err, errors.New("main module path is unavailable; set component.Metadata.ID"))
		}
	}
	var defaultID string
	if m.ID == "" {
		m.ID = path.Base(source)
		if role == manifest.RoleAdapter {
			m.ID = "alonabot-adapter-" + platform
		}
		defaultID = m.ID
	}
	if m.Name == "" {
		m.Name = m.ID
	}
	if m.Version == "" {
		m.Version = metadataVersion
	}
	raw, err := m.projectManifest(source, role, platform)
	if err != nil {
		return Binding{}, errors.Join(m.Err, err)
	}

	// 2. 收集只读翻译快照与资源文件系统，错误交给登记阶段汇总。
	translations, translationErr := readCatalogs(m.I18n)
	assets, assetsErr := unwrapDirectory(m.Assets, AssetsDirectory)
	resources := Resources{
		Manifest: raw, ConfigSchema: m.ConfigSchema, I18n: translations, Assets: assets, PageRoot: m.PageRoot,
		InferSchemas: true, Err: errors.Join(m.Err, translationErr, assetsErr),
	}
	if role == manifest.RoleAdapter {
		resources.ConfigSchema, resources.AdapterConfigSchema = m.PluginSchema, m.ConfigSchema
	}
	return Binding{Entry: entry, Resources: resources, DefaultID: defaultID}, nil
}

// CheckIdentity 核对已解析清单的角色与 Adapter 平台，防止将资源绑定到另一组件。
func CheckIdentity(project *manifest.Manifest, role manifest.Role, adapterID string) error {
	if project.Role != role {
		return fmt.Errorf("component %s has role %s, expected %s", project.ID, project.Role, role)
	}
	if role == manifest.RoleAdapter && project.AdapterID != adapterID {
		return fmt.Errorf("component %s declares adapter_id %q, registry uses %q", project.ID, project.AdapterID, adapterID)
	}
	return nil
}

// projectManifest 应用代码填写的身份字段，并保留原有角色、依赖和其他工程声明。
func (m Metadata) projectManifest(source string, role manifest.Role, platform string) ([]byte, error) {
	if m.Project == nil {
		project := map[string]string{"id": m.ID, "name": m.Name, "version": m.Version, "source": source, "role": string(role)}
		if role == manifest.RoleAdapter {
			project["adapter_id"] = platform
		}
		return json.Marshal(project)
	}

	var document yaml.Node
	if err := yaml.Unmarshal(m.Project, &document); err != nil {
		return nil, err
	}
	project := document.Content[0]
	changed := false
	for _, field := range []struct{ name, value string }{{"id", m.ID}, {"name", m.Name}, {"version", m.Version}} {
		index := 0
		for ; index < len(project.Content); index += 2 {
			if project.Content[index].Value == field.name {
				break
			}
		}
		if index == len(project.Content) {
			// 直接声明覆盖 YAML 合并键提供的身份值。
			key, value := new(yaml.Node), new(yaml.Node)
			key.SetString(field.name)
			value.SetString(field.value)
			project.Content = append(project.Content, key, value)
			changed = true
		} else if project.Content[index+1].Value != field.value {
			project.Content[index+1].SetString(field.value)
			changed = true
		}
	}

	if !changed {
		return m.Project, nil
	}
	return yaml.Marshal(&document)
}

// Subdirectory 返回可选工程子目录；同名普通文件属于资源布局错误。
func Subdirectory(files fs.FS, name string) (fs.FS, error) {
	info, err := fs.Lstat(files, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", name, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s must be a directory", name)
	}
	sub, err := fs.Sub(files, name)
	if err != nil {
		return nil, fmt.Errorf("open %s directory: %w", name, err)
	}
	return sub, nil
}

// unwrapDirectory 支持根目录内容和保留单一工程前缀的 embed.FS。
func unwrapDirectory(files fs.FS, prefix string) (fs.FS, error) {
	if files == nil {
		return nil, nil
	}
	embedded, ok := files.(embed.FS)
	if !ok {
		return files, nil
	}
	entries, err := embedded.ReadDir(".")
	if err != nil {
		return nil, fmt.Errorf("read %s filesystem: %w", prefix, err)
	}
	if len(entries) == 1 && entries[0].Name() == prefix && entries[0].IsDir() {
		return Subdirectory(files, prefix)
	}
	return files, nil
}

// readCatalogs 读取根目录的语言 JSON 文件，保留每个读取错误。
func readCatalogs(files fs.FS) (map[string][]byte, error) {
	if files == nil {
		return nil, nil
	}
	files, err := unwrapDirectory(files, I18nDirectory)
	if err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, fmt.Errorf("read i18n directory: %w", err)
	}
	catalogs := make(map[string][]byte)
	var failures []error
	for _, file := range entries {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		raw, err := fs.ReadFile(files, file.Name())
		if err != nil {
			failures = append(failures, fmt.Errorf("read i18n/%s: %w", file.Name(), err))
			continue
		}
		catalogs[file.Name()] = raw
	}
	if len(catalogs) == 0 && len(failures) == 0 {
		return nil, errors.New("i18n filesystem has no locale JSON files; pass i18n contents or a single i18n/ directory")
	}
	return catalogs, errors.Join(failures...)
}
