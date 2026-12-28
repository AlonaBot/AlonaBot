package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/AlonaBot/AlonaBot/contracts/configschema"
	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
	"github.com/AlonaBot/AlonaBot/internal/shared/configenv"
	"github.com/AlonaBot/AlonaBot/internal/shared/inproc"
	"github.com/AlonaBot/AlonaBot/internal/shared/oslock"
	"github.com/AlonaBot/AlonaBot/sdk/config"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/adapterhttp"
	"github.com/AlonaBot/AlonaBot/sdk/internal/convert"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

type botBuilder[I Instance] struct {
	adapter         Adapter[I]
	configured      bool
	instanceID      string
	config          map[string]any
	directory       string
	onEvent         func(context.Context, *message.Event) error
	eventConfigured bool
	http            *botHTTPSettings // Nil unless Listen was called.
	settingError    error
}

// NewBot configures one account for use directly in a Go process.
//
//	bot, err := adapter.NewBot(telegram.New()).Instance("notify", config).Start(ctx)
//
// Supply a configured adapter constructor. Registration and setting errors
// are reported by Start or Run. When using Instance with Run, call Listen
// to receive messages through QQ webhooks or OneBot 11 reverse WebSockets.
//
// Startup checks the resource manifest's role and platform. With an account
// schema, it applies defaults, expands complete ${NAME} references in declared
// fields and their child values, then validates the account configuration;
// unknown fields pass through unchanged. Without a schema the configuration is
// used as supplied.
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func NewBot[I Instance](a Adapter[I]) *botBuilder[I] { return &botBuilder[I]{adapter: a} }

// Instance sets the account name and its platform-specific values.
//
//	builder.Instance("notify", map[string]any{"token": platformToken})
//
// Set this once. A duplicate or invalid SID instance name fails startup.
// Startup encodes config as JSON, using an empty object for nil, and completes
// and validates the values against a declared account schema, resolving complete
// ${NAME} references in declared values before validation. Run uses
// this account without reading bot.json. With Run, Instance needs Listen
// to receive messages through QQ webhooks or OneBot 11 reverse WebSockets.
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func (b *botBuilder[I]) Instance(id string, config map[string]any) *botBuilder[I] {
	if b.configured {
		b.settingError = errors.Join(b.settingError, errcode.InvalidArgument.New("bot instance is already configured"))
		return b
	}
	b.configured, b.instanceID, b.config = true, id, config
	return b
}

// DataDir chooses the directory for adapter files and persisted receive cursors.
//
//	builder.DataDir("/var/lib/notifications")
//
// An empty directory uses a temporary directory with Start and "data" with Run.
// Startup reports directory errors and rejects an active bot with the same
// data directory, platform and instance name.
//
// See https://alonabot.github.io/en/docs/tutorial/storage#save-files.
func (b *botBuilder[I]) DataDir(dir string) *botBuilder[I] {
	b.directory = dir
	return b
}

// OnEvent sets the callback that completes before the receive cursor is saved.
//
//	builder.OnEvent(func(ctx context.Context, event *message.Event) error { log.Print(event.Session); return nil })
//
// A nil callback discards events. The adapter controls delivery concurrency.
// If a callback returns an error or panics, the Bot keeps the old cursor.
// To stop from a callback, cancel the startup context and return. Wait for
// the Bot to stop only after the callback has returned.
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func (b *botBuilder[I]) OnEvent(handler func(context.Context, *message.Event) error) *botBuilder[I] {
	b.onEvent, b.eventConfigured = handler, true
	return b
}

// Bot owns a running adapter account, its HTTP routes and receive progress.
// Cancel the context passed to Start or call Stop to release its resources.
type Bot struct {
	binding      botDispatch
	instance     Instance // Set before Start returns.
	instanceID   string
	accountID    atomic.Pointer[string] // Published after Adapter.Start verifies the account.
	adapterID    string
	capabilities []*pb.Capability
	definitions  *validate.Definitions
	operations   []botOperation
	routes       []registry.HTTPRoute
	onEvent      func(context.Context, *message.Event) error
	directory    string
	cursorPath   string       // Scoped to the configured data directory, platform and instance.
	cursorLock   *oslock.Lock // Held from before reading the cursor until callbacks drain.
	temporary    bool         // Only directories allocated by the SDK are removed on cleanup.
	lifetime     context.Context
	cancel       context.CancelCauseFunc
	// mu protects cursor writes and fatal reports. When shutdown starts, it
	// prevents new callbacks from being admitted while existing ones drain.
	mu        sync.Mutex
	inflight  sync.WaitGroup // Admission increments under mu before cleanup can wait.
	done      chan struct{}  // Closed after cleanup publishes waitError.
	waitError error          // Published by closing done.
}

type botDispatch interface {
	sendChain(Instance, context.Context, *pb.Target, *pb.MessageChain, bool) (*message.SendResult, *errcode.Error)
	Action(Instance, context.Context, string, string, uint32, json.RawMessage) (json.RawMessage, *errcode.Error)
}

// Start opens the configured account and ties its lifetime to ctx.
//
//	bot, err := builder.Start(ctx)
//
// Startup reports setting, registration, directory and adapter errors and
// removes temporary data on failure. Mount [Bot.Handler] in the host HTTP
// server. A builder configured with Listen returns an error.
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func (b *botBuilder[I]) Start(ctx context.Context) (*Bot, error) {
	config, err := b.configurationJSON()
	if b.http != nil {
		err = errors.Join(err, errcode.InvalidArgument.New("mount bot.Handler when using Start; Listen is only available with Run"))
	}
	if err != nil {
		return nil, err
	}

	return b.start(ctx, config)
}

// configurationJSON reports the builder's setting errors and encodes account values before startup.
func (b *botBuilder[I]) configurationJSON() ([]byte, error) {
	id, _, _, _, idError := message.ParseSID(message.SID(b.instanceID, message.ChatPrivate, "account", ""))
	if idError != nil || id != b.instanceID {
		idError = errcode.InvalidArgument.Errorf("invalid bot instance name %q", b.instanceID)
	}
	values := b.config
	if values == nil {
		values = map[string]any{}
	}
	config, encodeError := json.Marshal(values)
	if encodeError != nil {
		encodeError = fmt.Errorf("encode bot account configuration: %w", encodeError)
	}
	return config, errors.Join(b.settingError, idError, encodeError)
}

// start opens a standalone account with the JSON settings in raw.
// The bot holds the cursor lock until it shuts down.
// If startup fails after opening the directory, clean it up. Report
// any cleanup errors with the startup error. Leave permanent directories in place.
func (b *botBuilder[I]) start(ctx context.Context, raw []byte) (_ *Bot, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// 1. Validate registration and account settings before taking any
	// data-directory resources. Report the validation errors together.
	binding := Bind(b.adapter)
	descriptor, declarationError := binding.Freeze()
	routes, routeError := adapterhttp.Collect(binding.Owner())
	routeError = errors.Join(routeError, checkBotRoutes(routes))
	resources, resourceError := binding.botResources()
	var prepared registry.PreparedConfig
	var configError error
	if resourceError == nil {
		prepared, configError = prepareBotAccount(raw, resources.AdapterConfigSchema)
	}
	if err := errors.Join(declarationError, routeError, resourceError, resources.Err, configError); err != nil {
		return nil, err
	}
	operations, err := botOperations(descriptor.Actions)
	if err != nil {
		return nil, err
	}

	// 2. Reserve the data directory and load the cursor before starting the platform. On later failure,
	// release the cursor lock and remove only a temporary directory; keep existing account data.
	directory, err := openBotDirectory(b.directory)
	if err != nil {
		return nil, err
	}
	lifetime, cancel := context.WithCancelCause(registry.WithComponentDirectory(ctx, directory))
	bot := &Bot{
		binding: binding, instanceID: b.instanceID, adapterID: descriptor.AdapterID,
		capabilities: convert.CapabilitiesToProto(descriptor.Capabilities), definitions: binding.definitions,
		onEvent: b.onEvent, operations: operations, routes: routes,
		directory: directory, temporary: b.directory == "", lifetime: lifetime, cancel: cancel,
		cursorPath: filepath.Join(directory, ".alonabot-cursors", descriptor.AdapterID, b.instanceID+".cursor"),
		done:       make(chan struct{}),
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, bot.cleanup())
		}
	}()
	cursor, err := bot.loadCursor()
	if err != nil {
		return nil, err
	}

	// 3. Start the platform with the prepared settings and saved cursor. Return a Bot only after the platform
	// provides its account ID and startup has not been canceled.
	request := StartRequest{InstanceID: b.instanceID, ConfigJSON: prepared.JSON, Cursor: cursor, Config: config.Config(prepared.Config), DataDir: directory}
	instance, err := binding.Start(lifetime, request, (*botCore)(bot))
	if err != nil {
		return nil, fmt.Errorf("start bot instance %q: %w", b.instanceID, err)
	}
	bot.instance = instance
	account := instance.Account().ID
	if account == "" {
		return nil, errcode.InvalidArgument.New("adapter returned an empty account ID")
	}
	bot.accountID.Store(&account)
	if lifetime.Err() != nil {
		if failure, ok := context.Cause(lifetime).(botReceiveError); ok {
			return nil, failure.ErrorValue
		}
		return nil, lifetime.Err()
	}

	go bot.finish()
	return bot, nil
}

// botResources resolves the account resources and checks authored and injected manifests against the registry.
func (b *boundAdapter[I]) botResources() (componentresources.Resources, error) {
	declaration := inproc.AdapterDeclaration(b)
	binding, err := declaration.BindingFor(inproc.AdapterEntry(b.Owner()), manifest.RoleAdapter, b.AdapterID())
	if err != nil {
		return binding.Resources, err
	}
	// A synthetic manifest already uses this registry's platform and role.
	if binding.Resources.InferSchemas && declaration.Project == nil {
		return binding.Resources, nil
	}

	project, err := manifest.ParseProject(binding.Resources.Manifest)
	if err != nil {
		return binding.Resources, fmt.Errorf("adapter %s project manifest: %w", b.AdapterID(), err)
	}
	return binding.Resources, componentresources.CheckIdentity(project.Manifest, manifest.RoleAdapter, b.AdapterID())
}

// prepareBotAccount builds the settings used to start a standalone bot.
// If rawSchema is nil, keep the original JSON and leave Config empty.
// Otherwise build Config from the fields named in the schema.
// Keep the other JSON keys in the full document. Return no settings on error.
func prepareBotAccount(config, rawSchema []byte) (registry.PreparedConfig, error) {
	// 1. Decide whether there is a schema to apply. Without one, give the
	// bot the original JSON and no typed fields. Otherwise parse the schema
	// and read the JSON without rounding integers.
	if rawSchema == nil {
		return registry.PreparedConfig{JSON: config}, nil
	}

	schema, problems := configschema.Parse(rawSchema)
	if len(problems) != 0 {
		return registry.PreparedConfig{}, fmt.Errorf("adapter instance schema: %v", problems)
	}

	var values map[string]any
	decoder := json.NewDecoder(bytes.NewReader(config))
	decoder.UseNumber()
	if err := decoder.Decode(&values); err != nil {
		return registry.PreparedConfig{}, fmt.Errorf("decode bot account configuration: %w", err)
	}

	// 2. Complete the settings before validation so required fields and
	// constraints are checked against defaults and expanded values.
	schema.Complete(values)
	if err := configenv.ExpandDeclared(schema.Fields(), values); err != nil {
		return registry.PreparedConfig{}, err
	}
	if err := schema.Validate(values); err != nil {
		return registry.PreparedConfig{}, err
	}

	// 3. Return the full JSON and the typed view from the same verified
	// settings. PreparedValues does not run another round of corrections.
	raw, err := json.Marshal(values)
	if err != nil {
		return registry.PreparedConfig{}, fmt.Errorf("encode prepared bot account: %w", err)
	}
	return registry.PreparedValues(schema, raw)
}

// openBotDirectory creates the configured directory or an isolated temporary directory.
func openBotDirectory(directory string) (string, error) {
	if directory == "" {
		return os.MkdirTemp("", "alonabot-bot-*")
	}

	absolute, err := filepath.Abs(directory)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absolute, 0700); err != nil {
		return "", fmt.Errorf("create bot data directory: %w", err)
	}
	return absolute, nil
}

// begin admits one operation and links its context to this bot's lifetime.
func (b *Bot) begin(ctx context.Context) (context.Context, func(), *errcode.Error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.lifetime.Err() != nil {
		return nil, nil, errcode.FailedPrecondition.New("bot has stopped")
	}

	b.inflight.Add(1)
	call, cancel := context.WithCancel(registry.WithComponentDirectory(ctx, b.directory))
	unlink := context.AfterFunc(b.lifetime, cancel)
	return call, func() {
		unlink()
		cancel()
		b.inflight.Done()
	}, nil
}

// finish stops the platform and publishes the terminal error once cleanup finishes.
func (b *Bot) finish() {
	<-b.lifetime.Done()
	if failure, ok := context.Cause(b.lifetime).(botReceiveError); ok {
		b.waitError = failure.ErrorValue
	}
	b.waitError = errors.Join(b.waitError, b.cleanup())
	close(b.done)
}

// cleanup stops adapter I/O and removes temporary files after admitted calls finish.
func (b *Bot) cleanup() error {
	// 1. Cancel the Bot under the admission lock so no new callbacks start while the existing ones drain.
	b.mu.Lock()
	b.cancel(nil)
	b.mu.Unlock()

	// 2. Stop platform I/O and wait for callbacks already using the directory.
	var err error
	if b.instance != nil {
		err = b.instance.Stop(context.WithoutCancel(b.lifetime))
	}
	b.inflight.Wait()

	// 3. After the last callback returns, release the cursor lock and remove only SDK-owned temporary data.
	if b.cursorLock != nil {
		err = errors.Join(err, b.cursorLock.Unlock())
	}
	if b.temporary {
		err = errors.Join(err, os.RemoveAll(b.directory))
	}
	return err
}

// Wait waits for shutdown and returns the receive failure or cleanup error, if any.
//
//	err := bot.Wait()
//
// Concurrent callers receive the same result. Normal shutdown returns nil.
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func (b *Bot) Wait() error {
	<-b.done
	return b.waitError
}

// Stop initiates shutdown and waits for the platform and local cleanup.
//
//	err := bot.Stop(ctx)
//
// Calls may be repeated or concurrent. Cancellation of ctx ends this wait;
// shutdown continues and its result remains available to Wait.
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func (b *Bot) Stop(ctx context.Context) error {
	b.cancel(nil)
	select {
	case <-b.done:
		return b.waitError
	default:
	}

	select {
	case <-b.done:
		return b.waitError
	case <-ctx.Done():
		return ctx.Err()
	}
}
