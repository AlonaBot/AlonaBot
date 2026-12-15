package component

import (
	"io/fs"

	"github.com/AlonaBot/AlonaBot/internal/componentresources"
)

// Metadata supplies component resources for ordinary Go builds. Omitted
// identity fields use the component's default ID, name and version.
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
	m, hidden := componentresources.MetadataFromFS(files)
	return Metadata{ID: m.ID, Name: m.Name, Version: m.Version, ConfigSchema: m.ConfigSchema, I18n: m.I18n, Assets: m.Assets, privateMetadata: hidden}
}
