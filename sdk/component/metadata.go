package component

import (
	"io/fs"

	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

// Metadata supplies component resources for ordinary Go builds. Omitted
// identity fields use the component's default ID, name and version: the name
// defaults to the ID and the version to 0.0.0. Set ID to keep configuration and
// data identity stable. Resources injected by the CLI take precedence. Symbolic
// links in Assets fail startup with their path.
type Metadata struct {
	ID, Name, Version string
	ConfigSchema      []byte // Plugin configuration, or account configuration for an adapter.
	I18n              fs.FS  // Locale JSON files at the root, or an embed.FS with only i18n/.
	Assets            fs.FS  // Regular files and directories, or an embed.FS with only assets/.
	privateMetadata
}

type privateMetadata = componentresources.PrivateMetadata

// FromFS loads component resources from the root of files.
//
//	//go:embed plugin.yaml plugin_config_schema.json i18n assets skills
//	var files embed.FS
//	p := sdk.NewPlugin(component.FromFS(files))
//
// The root must contain plugin.yaml. Optional configuration schemas and
// subdirectories retain their project layout. For an adapter, ConfigSchema
// comes from adapter_config_schema.json, and plugin_config_schema.json is kept
// as its component configuration. I18n and Assets expose the
// contents of their respective directories. Embed the full pages.dir tree
// alongside plugin.yaml for Core to serve extension pages. Include skills/ or
// the directory declared in skills for bundled skills. Startup reports read errors
// alongside registration errors.
//
// See [Plugin project layout].
//
// [Plugin project layout]: https://alonabot.github.io/en/docs/tutorial/project
func FromFS(files fs.FS) Metadata {
	m, hidden := componentresources.MetadataFromFS(files)
	return Metadata{ID: m.ID, Name: m.Name, Version: m.Version, ConfigSchema: m.ConfigSchema, I18n: m.I18n, Assets: m.Assets, privateMetadata: hidden}
}
