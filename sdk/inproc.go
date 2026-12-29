package sdk

import (
	"context"
	"errors"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/internal/adapterruntime"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/internal/session"
)

// launchAccess keeps the SDK entry points private to internal launchers.
type launchAccess = inproc.Access[componentRunner]

// adapterConfig lets an adapter use plugin configuration and hot-update callbacks.
type adapterConfig interface {
	// PluginConfig returns a non-nil Plugin with its configuration callbacks
	// registered. The SDK prepares it before Start reads its values.
	PluginConfig() *Plugin
}

// adapterConfigHost bridges a Plugin's configuration state into adapterruntime.
type adapterConfigHost struct {
	plugin *Plugin
}

// adapterConfigForOwner returns a ConfigHost backed by the adapter's registered Plugin or an empty Plugin.
func adapterConfigForOwner(owner any) adapterruntime.ConfigHost {
	if configurable, ok := owner.(adapterConfig); ok {
		return adapterConfigHost{plugin: configurable.PluginConfig()}
	}
	return adapterConfigHost{plugin: NewPlugin()}
}

// BindAndFreeze attaches build resources and freezes the adapter's configuration Plugin.
func (h adapterConfigHost) BindAndFreeze(binding componentresources.Binding) error {
	h.plugin.bindResources(binding)
	if err := errors.Join(h.plugin.errs...); err != nil {
		return err
	}
	h.plugin.freeze()
	return nil
}

// Prepare validates and publishes the adapter's base configuration and binds profile lookups.
func (h adapterConfigHost) Prepare(l session.Launch, boot *pb.Bootstrap) (registry.PreparedConfig, []byte, error) {
	prepared, err := prepareComponentConfig(l, boot, h.plugin)
	if err != nil {
		return prepared, nil, err
	}
	h.plugin.setConfig(prepared, boot.GetConfigRevision())
	l.Runtime.BindProfiles(&h.plugin.configState)
	return prepared, h.plugin.configSchemaHash(), nil
}

// SetProfileOverrides parses and publishes the initial profile overrides from Bootstrap.
func (h adapterConfigHost) SetProfileOverrides(ctx context.Context, boot *pb.Bootstrap) error {
	return h.plugin.setProfileOverrides(ctx, boot.GetProfileOverridesJson(), boot.GetConfigPresets())
}

// HandleConfig serves Core configuration hot-update RPCs for the adapter.
func (h adapterConfigHost) HandleConfig(ctx context.Context, in *wire.Inbound) wire.Response {
	return h.plugin.updateConfig(ctx, in)
}

// HandleProfileOverrides serves Core profile override updates for the adapter.
func (h adapterConfigHost) HandleProfileOverrides(ctx context.Context, in *wire.Inbound) wire.Response {
	return h.plugin.changeProfileOverrides(ctx, in)
}

// AdapterConfigSchema returns the adapter account configuration schema bytes.
func (h adapterConfigHost) AdapterConfigSchema() []byte {
	return h.plugin.binding.Resources.AdapterConfigSchema
}

type componentRunner struct{}

var _ inproc.Source[componentRunner] = (*Plugin)(nil)
var _ inproc.Runner[*Plugin, adapterruntime.Binding] = componentRunner{}

// PluginResources selects the plugin resources for this entry.
func (componentRunner) PluginResources(p *Plugin, entry string) (componentresources.Binding, error) {
	return p.metadata.BindingFor(entry, manifest.RolePlugin, "")
}

// Plugin starts a plugin with the host's explicit parameters.
func (componentRunner) Plugin(p *Plugin, l *inproc.Launch) error {
	launch, err := session.InProcessLaunch(l)
	if err != nil {
		return err
	}
	return run(p, launch, l.Binding)
}

// PluginProcess starts a standalone plugin with explicitly bound resources.
func (componentRunner) PluginProcess(p *Plugin, binding componentresources.Binding) error {
	return runProcess(p, binding)
}

// Adapter starts a bound adapter inside the host process.
func (componentRunner) Adapter(a adapterruntime.Binding, l *inproc.Launch) error {
	launch, err := session.InProcessLaunch(l)
	if err != nil {
		return err
	}
	return adapterruntime.RunSession(a, launch, l.Binding, l.AdapterFixture, adapterConfigForOwner)
}

// AdapterProcess starts a standalone adapter with explicitly bound resources.
func (componentRunner) AdapterProcess(a adapterruntime.Binding, binding componentresources.Binding) error {
	return adapterruntime.RunProcess(a, binding, adapterConfigForOwner)
}
