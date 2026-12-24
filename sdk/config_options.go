package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/options"
	"github.com/AlonaBot/AlonaBot/sdk/permission/caller"
	"github.com/google/jsonschema-go/jsonschema"
)

// ConfigOptions registers a private source of selectable configuration values.
//
// Pass search text and the requested limit to your catalog's search method.
//
//	p.ConfigOptions("projects", func(ctx context.Context, q options.Query) (options.Page, error) {
//		return catalog.SearchProjects(ctx, q.Search, q.Limit)
//	})
//
// Resolve saved values by ID so they can be displayed even outside the current search page.
//
//	p.ConfigOptions("projects", func(ctx context.Context, q options.Query) (options.Page, error) {
//		if len(q.Values) != 0 {
//			return catalog.ProjectsByID(ctx, q.Values)
//		}
//		return catalog.SearchProjects(ctx, q.Search, q.Limit)
//	})
//
// Set options_from.source in the field schema to the qualified service name,
// for example "my-plugin/projects". Service names must be unique within the
// plugin. Registration rejects an invalid name or nil fn.
// An error from fn fails the options request.
//
// See [Dynamic options].
//
// [Dynamic options]: https://alonabot.github.io/en/docs/advanced/config#dynamic-options
func (p *Plugin) ConfigOptions(name string, fn func(context.Context, options.Query) (options.Page, error)) {
	registerConfigOptions(&p.scope, name, fn)
}

// ConfigOptions registers an option source owned by this subplugin.
//
//	sub.ConfigOptions("choices", loadChoices)
//
// See [Plugin.ConfigOptions] for the service name and callback requirements.
func (s *SubPlugin) ConfigOptions(name string, fn func(context.Context, options.Query) (options.Page, error)) {
	registerConfigOptions(&s.scope, name, fn)
}

// registerConfigOptions adds a private service with fixed query and page schemas.
func registerConfigOptions(scope *pluginScope, serviceName string, fn func(context.Context, options.Query) (options.Page, error)) {
	scope.plugin.checkRegistration()
	b := &serviceRegistration{Scope: scope, Name: serviceName, Encoding: pb.PayloadEncoding_PAYLOAD_ENCODING_JSON, Permission: caller.Self, Handles: 1}
	b.Prepare = func() (serviceRoute, error) {
		if fn == nil {
			return serviceRoute{}, fmt.Errorf("options handler is nil")
		}

		// 1. Build the SDK-owned schemas without plugin-generated resources.
		input, err := jsonschema.For[options.Query](nil)
		if err != nil {
			return serviceRoute{}, fmt.Errorf("build options query schema: %w", err)
		}
		output, err := jsonschema.For[options.Page](nil)
		if err != nil {
			return serviceRoute{}, fmt.Errorf("build options page schema: %w", err)
		}
		inputSchema, err := input.Resolve(nil)
		if err != nil {
			return serviceRoute{}, err
		}
		outputSchema, err := output.Resolve(nil)
		if err != nil {
			return serviceRoute{}, err
		}

		// 2. Validate both sides of the callback through the existing RPC envelope.
		route := b.route(validate.OptionsQuerySchemaID, validate.OptionsPageSchemaID, registry.SchemaVersion, registry.SchemaVersion, func(c serviceView, data []byte, finish func()) ([]byte, error) {
			if err := registry.ValidateJSON(inputSchema, data); err != nil {
				return nil, errors.Join(errcode.InvalidArgument.New("invalid options query"), err)
			}
			var q options.Query
			if err := json.Unmarshal(data, &q); err != nil {
				return nil, errors.Join(errcode.InvalidArgument.New("decode options query"), err)
			}
			page, err := func() (options.Page, error) {
				defer finish()
				return fn(c, q)
			}()
			if err != nil {
				return nil, err
			}
			if page.Options == nil {
				page.Options = []options.Option{} // The fixed schema requires an array for empty results.
			}
			data, err = json.Marshal(page)
			if err != nil {
				return nil, fmt.Errorf("encode options page: %w", err)
			}
			if err := registry.ValidateJSON(outputSchema, data); err != nil {
				return nil, fmt.Errorf("invalid options page: %w", err)
			}
			return data, nil
		})
		route.Descriptor.GetService().OptionsSource = true
		return route, nil
	}
	scope.plugin.services.Builders = append(scope.plugin.services.Builders, b)
}
