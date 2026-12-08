package component

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/componentresources"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
)

// Metadata supplies component resources for ordinary Go builds. Omitted
// identity fields use the component's default ID, name and version.
type Metadata struct {
	ID, Name, Version string
	ConfigSchema      []byte // Plugin configuration, or account configuration for an adapter.
	I18n              fs.FS  // Locale JSON files at the root, or an embed.FS with only i18n/.
	Assets            fs.FS  // Regular files and directories, or an embed.FS with only assets/.
	project           []byte
	pluginSchema      []byte
	readError         error
}

// FromFS loads component resources from the root of files.
//
//	//go:embed plugin.yaml plugin_config_schema.json i18n assets
//	var files embed.FS
//	p := sdk.NewPlugin(component.FromFS(files))
//
// The root must contain plugin.yaml. Optional configuration schemas and
// subdirectories retain their project layout. I18n and Assets expose the
// contents of their respective directories. Startup reports read errors
// alongside registration errors.
//
// See [Plugin project layout].
//
// [Plugin project layout]: https://alonabot.github.io/en/docs/tutorial/project
func FromFS(files fs.FS) Metadata {
	// 1. Load the project identity while retaining the complete manifest.
	var metadata Metadata
	if files == nil {
		metadata.readError = errors.New("component filesystem is nil")
		return metadata
	}
	raw, err := fs.ReadFile(files, componentresources.ManifestFile)
	role := manifest.RolePlugin
	if err == nil {
		var parsed *manifest.Result
		parsed, err = manifest.ParseProject(raw)
		if err == nil {
			m := parsed.Manifest
			metadata.ID, metadata.Name, metadata.Version = m.ID, m.Name, m.Version
			metadata.project, role = raw, m.Role
		}
	}
	if err != nil {
		metadata.readError = fmt.Errorf("%s: %w", componentresources.ManifestFile, err)
	}

	// 2. Keep account configuration separate from the adapter's own configuration.
	plugin, pluginErr := readOptional(files, componentresources.PluginSchemaFile)
	account, accountErr := readOptional(files, componentresources.AdapterSchemaFile)
	metadata.ConfigSchema = plugin
	if role == manifest.RoleAdapter {
		metadata.ConfigSchema, metadata.pluginSchema = account, plugin
	} else if account != nil && err == nil {
		metadata.readError = fmt.Errorf("%s requires role adapter in %s", componentresources.AdapterSchemaFile, componentresources.ManifestFile)
	}
	var i18nErr, assetsErr error
	metadata.I18n, i18nErr = componentresources.Subdirectory(files, componentresources.I18nDirectory)
	metadata.Assets, assetsErr = componentresources.Subdirectory(files, componentresources.AssetsDirectory)
	metadata.readError = errors.Join(metadata.readError, pluginErr, accountErr, i18nErr, assetsErr)
	return metadata
}

// readOptional reads a declared schema and preserves read failures other than absence.
func readOptional(files fs.FS, name string) ([]byte, error) {
	data, err := fs.ReadFile(files, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return data, nil
}

// init bridges private Metadata fields to both SDK constructors without exposing new methods.
func init() {
	registry.ComponentMetadata = func(value any) componentresources.Metadata {
		m := value.(Metadata)
		return componentresources.Metadata{
			ID: m.ID, Name: m.Name, Version: m.Version, ConfigSchema: m.ConfigSchema, I18n: m.I18n, Assets: m.Assets,
			Project: m.project, PluginSchema: m.pluginSchema, Err: m.readError,
		}
	}
}
