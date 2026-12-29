package sdk

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	permissionapi "github.com/AlonaBot/AlonaBot/sdk/permission"
)

// SubPlugin groups registrations and exposes a matching configuration view.
type SubPlugin struct {
	*httpRegistrationState
	scope      pluginScope
	commands   CommandGroup
	usesConfig bool // set during registration to require a matching schema object
}

// Sub groups related registrations under a subplugin ID.
//
// Keep registrations for one feature together.
//
//	notes := p.Sub("notes")
//	notes.Command("list").Handle(func(c *sdk.CommandContext) error { return c.Reply("No entries yet.") })
//
// Set an actor permission shared by the feature's commands and buttons.
//
//	resolveReport := button.New[string]("resolve-report")
//	moderation := p.Sub("moderation").Permission(permission.ChatAdmin)
//	moderation.Command("review").Handle(func(c *sdk.CommandContext) error {
//		return c.Reply("No pending reports.")
//	})
//	moderation.OnButton(resolveReport).Handle(func(c *sdk.ButtonContext, id string) error {
//		return c.Reply(id)
//	})
//
// id must be unique within the plugin and contain only ASCII letters, digits,
// underscores or hyphens. Empty, invalid or repeated IDs fail registration.
//
// See [Register subplugins].
//
// [Register subplugins]: https://alonabot.github.io/en/docs/advanced/subplugins#register-subplugins
func (p *Plugin) Sub(id string) *SubPlugin {
	p.checkRegistration()
	s := &SubPlugin{httpRegistrationState: &p.httpRegistrationState}
	s.commands = CommandGroup{plugin: p, subID: id}
	s.scope = pluginScope{plugin: p, subID: id, commands: &s.commands}
	p.subs = append(p.subs, s)
	return s
}

// Permission sets the default for commands, text matches, Raw, and buttons, including their continuations.
//
//	action := button.New[string]("view-note")
//	sub := p.Sub("notes").Permission(permission.Admin)
//	sub.OnButton(action).Handle(func(c *sdk.ButtonContext, id string) error { return c.Reply(id) })
//
// Registration uses the final default, so calling Permission before or after
// registering routes gives the same result. An explicit route permission,
// including permission.Anyone, takes precedence; nested command groups use the
// closest explicit group permission. Core admits a button click by the
// clicker's permissions, and without a default a button route that omits
// Permission accepts every clicker. Event routes and services use their own
// declarations. Account events and scheduled tasks have no actor permission
// requirement.
// Hook declarations carry this default, and Core runs Hooks without checking it.
//
// See [Subplugin permissions].
//
// [Subplugin permissions]: https://alonabot.github.io/en/docs/advanced/subplugins#subplugin-permissions
func (s *SubPlugin) Permission(p permissionapi.Permission) *SubPlugin {
	s.commands.Permission(p)
	return s
}

// Config returns a view of the configuration object named after the subplugin.
//
//	sub.Command("limit").Handle(func(c *sdk.CommandContext) error {
//		slog.Info("Configured limit", "limit", sub.Config(c).Int("limit"))
//		return nil
//	})
//
// Call sub.Config() during registration so the SDK can verify the matching
// object in the generated config schema, or pass an optional target
// ([context.Context], profile ID string, or nil) following [Plugin.Config].
// Values may be read only after preparation; earlier reads panic.
//
// See [Subplugin configuration].
//
// [Subplugin configuration]: https://alonabot.github.io/en/docs/advanced/subplugins#subplugin-configuration
func (s *SubPlugin) Config(target ...any) config.Config {
	if !s.scope.plugin.running.Load() {
		s.usesConfig = true
	}
	if len(target) > 0 && s.scope.plugin.running.Load() {
		return s.scope.plugin.Config(target...).Object(s.scope.subID)
	}
	selected := append([]any(nil), target...)
	view := registry.BindConfig(func() registry.Config {
		return registry.Config(s.scope.plugin.Config(selected...).Object(s.scope.subID))
	})
	return config.Config(view)
}

// checkSubPlugins checks unique IDs and requires a declared schema object for each requested configuration view.
func (p *Plugin) checkSubPlugins() error {
	var errs []error
	seen := make(map[string]bool)
	var schema map[string]json.RawMessage
	// Load the generated schema only for subplugins that requested a configuration view.
	for _, s := range p.subs {
		id := s.scope.subID
		valid := id != ""
		for _, c := range []byte(id) {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-' {
				valid = false
			}
		}
		if !valid {
			errs = append(errs, fmt.Errorf("invalid sub-plugin ID %q", id))
		}
		if seen[id] {
			errs = append(errs, fmt.Errorf("sub-plugin %q registered twice", id))
		}
		seen[id] = true

		if s.usesConfig {
			if schema == nil && len(p.binding.Resources.ConfigSchema) != 0 {
				if err := json.Unmarshal(p.binding.Resources.ConfigSchema, &schema); err != nil {
					errs = append(errs, fmt.Errorf("sub-plugin %q config schema: %w", id, err))
					continue
				}
			}
			var field struct {
				Type configschema.FieldType `json:"type"`
			}
			if raw := schema[id]; len(raw) != 0 {
				if err := json.Unmarshal(raw, &field); err != nil {
					errs = append(errs, fmt.Errorf("sub-plugin %q config declaration: %w", id, err))
					continue
				}
			}
			if field.Type != configschema.TypeObject {
				errs = append(errs, fmt.Errorf("sub-plugin %q requires a same-name top-level config object", id))
			}
		}
	}
	return errors.Join(errs...)
}

// Group returns a group with a shared command path prefix and default permission.
//
//	notes := sub.Group("notes")
//	notes.Command("list").Handle(func(c *sdk.CommandContext) error { return c.Reply("No entries yet.") })
//
// See [Plugin.Group] for more examples.
func (r *SubPlugin) Group(name string) *CommandGroup { return r.scope.commands.Group(name) }

// Command starts registering a command owned by this subplugin.
//
//	sub.Command("say").Handle(func(c *sdk.CommandContext, text string) error {
//		return c.Reply(text)
//	})
//
// The handler determines the parameters. Run checks the path and signature
// when collecting the registration.
//
// See [Plugin.Command] for more examples.
func (r *SubPlugin) Command(path ...string) *commandRoute[*CommandContext] {
	return r.scope.commands.Command(path...)
}

// Regex starts registering a match for a Go regular expression.
//
//	sub.Regex(`^say (.+)$`).Handle(func(c *sdk.RegexContext) error {
//		return c.Reply(c.Match()[1])
//	})
//
// Run rejects an invalid expression.
//
// See [Plugin.Regex] for more examples.
func (r *SubPlugin) Regex(expr string) *regexRoute {
	return r.scope.regex(expr)
}

// Keyword starts registering a match for text containing any of patterns.
//
//	sub.Keyword("hello").Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("Hi!")
//	})
//
// Run requires at least one nonempty pattern.
//
// See [Plugin.Keyword] for more examples.
func (r *SubPlugin) Keyword(patterns ...string) *textRoute[*MessageContext] {
	return r.scope.keyword(patterns...)
}

// StartsWith starts registering a match for text beginning with any of patterns.
//
//	sub.StartsWith("hello").Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("Hi!")
//	})
//
// Pattern requirements match [SubPlugin.Keyword].
//
// See [Plugin.StartsWith] for more examples.
func (r *SubPlugin) StartsWith(patterns ...string) *textRoute[*MessageContext] {
	return r.scope.startsWith(patterns...)
}

// EndsWith starts registering a match for text ending with any of patterns.
//
//	sub.EndsWith("?").Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("Let me check.")
//	})
//
// Pattern requirements match [SubPlugin.Keyword].
//
// See [Plugin.EndsWith] for more examples.
func (r *SubPlugin) EndsWith(patterns ...string) *textRoute[*MessageContext] {
	return r.scope.endsWith(patterns...)
}

// FullMatch starts registering a match for text equal to any of patterns.
//
//	sub.FullMatch("ping").Handle(func(c *sdk.MessageContext) error {
//		return c.Reply("pong")
//	})
//
// Pattern requirements match [SubPlugin.Keyword].
//
// See [Plugin.FullMatch] for more examples.
func (r *SubPlugin) FullMatch(patterns ...string) *textRoute[*MessageContext] {
	return r.scope.fullMatch(patterns...)
}

// Raw starts registering a catch-all message route after text matches and the Agent.
//
//	sub.Raw().Handle(func(c *sdk.MessageContext) error {
//		slog.Info("message reached the Raw stage")
//		return nil
//	})
//
// See [Plugin.Raw] for more examples.
func (r *SubPlugin) Raw() *rawRoute[*MessageContext] { return r.scope.raw() }

// On registers a typed conversation event in this subplugin. See [Plugin.On].
//
//	sub.On(event.MemberJoined).Handle(func(c *sdk.EventContext, e *message.MemberPayload) error {
//		return c.Reply("Welcome " + e.MemberExternalUserID)
//	})
func (r *SubPlugin) On[P any](event eventSubscriber[P]) *conversationEventBuilder[*EventContext, P] {
	return newConversationEventBuilder[*EventContext, P](r.scope.on("", event))
}

// Every registers a job with a fixed interval.
//
//	sub.Every("refresh", time.Hour).Handle(func(c *sdk.TaskContext) error {
//		slog.Info("refresh started")
//		return nil
//	})
//
// The job ID must be unique within the plugin, and d must be at least one second.
//
// See [Plugin.Every] for more examples.
func (r *SubPlugin) Every(jobID string, d time.Duration) *intervalBuilder {
	return r.scope.every(jobID, d)
}

// Cron registers a job with a five-field cron expression.
//
//	sub.Cron("digest", "0 9 * * *").Timezone("Asia/Shanghai").Handle(func(c *sdk.TaskContext) error {
//		slog.Info("digest started")
//		return nil
//	})
//
// The job ID must be unique within the plugin. The default time zone is UTC.
//
// See [Plugin.Cron] for more examples.
func (r *SubPlugin) Cron(jobID, expr string) *cronBuilder {
	return r.scope.cron(jobID, expr)
}
