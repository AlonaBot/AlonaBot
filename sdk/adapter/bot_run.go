package adapter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

const (
	// botConfigFile is read by Run when no account was provided.
	botConfigFile = "bot.json"
	// botDefaultListen supplies the address when bot.json leaves listen empty.
	botDefaultListen = "127.0.0.1:8090"
)

type botSettings struct {
	Instance string         `json:"instance"`
	Config   map[string]any `json:"config"`
	botHTTPSettings
}

type botHTTPSettings struct {
	Listen string `json:"listen"`
	Token  string `json:"token"`
}

// Listen sets the HTTP address and API token for Run.
//
//	err := builder.Listen("127.0.0.1:8090", apiToken).Run()
//
// Both values must be nonempty. Configure Listen once. It overrides both
// bot.json fields. When using Instance with Run, Listen is required to
// receive messages through QQ webhooks or OneBot 11 reverse WebSockets.
// Start reports an error and directs the caller to [Bot.Handler].
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func (b *botBuilder[I]) Listen(addr, token string) *botBuilder[I] {
	if b.http != nil {
		b.settingError = errors.Join(b.settingError, errcode.InvalidArgument.New("bot HTTP listener is already configured"))
		return b
	}

	b.http = &botHTTPSettings{Listen: addr, Token: token}
	if addr == "" {
		b.settingError = errors.Join(b.settingError, errcode.InvalidArgument.New("provide a nonempty HTTP address to Listen"))
	}
	if token == "" {
		b.settingError = errors.Join(b.settingError, errcode.InvalidArgument.New("provide a nonempty HTTP token to Listen"))
	}
	return b
}

// Run runs one account until it receives SIGINT, SIGTERM or a fatal adapter failure.
//
//	err := adapter.NewBot(telegram.New()).Run()
//
// Without Instance, Run reads bot.json in the working directory and opens
// HTTP at the file's listen address (default 127.0.0.1:8090). The HTTP token
// is required. Listen can supply both settings in place of the file fields.
//
// With Instance, Run uses only the code configuration. It opens HTTP only
// when Listen is set. Call Listen to receive messages through QQ webhooks
// or OneBot 11 reverse WebSockets when the account is set in code.
//
// Run writes events to standard output unless OnEvent is set. It stores bot
// files under data unless DataDir is set and returns any startup, receive
// or shutdown error.
//
// See https://alonabot.github.io/en/docs/develop/adapter.
func (b *botBuilder[I]) Run() error {
	// 1. Resolve the Bot settings before opening an account. An account supplied by the builder never reads bot.json.
	options := *b
	if !options.configured {
		settings, err := readBotSettings()
		if err != nil {
			return errors.Join(options.settingError, err)
		}
		options.Instance(settings.Instance, settings.Config)
		if options.http == nil {
			options.http = &settings.botHTTPSettings
			if options.http.Token == "" {
				options.settingError = errors.Join(options.settingError, errors.New("bot.json requires a nonempty HTTP token"))
			}
		}
	}
	if options.directory == "" {
		options.directory = "data"
	}
	if !options.eventConfigured {
		options.onEvent = printBotEvent
	}
	config, err := options.configurationJSON()
	if err != nil {
		return err
	}

	// 2. Open the account and serve HTTP only when configured. In either mode, a process signal stops the Bot.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if options.http != nil {
		return options.runHTTP(ctx, config)
	}
	bot, err := options.start(ctx, config)
	if err != nil {
		return err
	}
	return bot.Wait()
}

// runHTTP reserves the configured address before starting the adapter and stops both resources together.
func (b *botBuilder[I]) runHTTP(ctx context.Context, config []byte) error {
	// 1. Reserve the listening address before platform startup. If the address is taken, never open the account;
	// if account startup fails, release the listener.
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", b.http.Listen)
	if err != nil {
		return fmt.Errorf("listen for bot HTTP: %w", err)
	}
	bot, err := b.start(ctx, config)
	if err != nil {
		return errors.Join(err, listener.Close())
	}

	// 2. Serve until the Bot or listener stops, then close the other resource too. Return any shutdown errors.
	server := &http.Server{Handler: bot.Handler(b.http.Token)}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()

	select {
	case <-bot.lifetime.Done():
		err = server.Close()
		if serveError := <-served; !errors.Is(serveError, http.ErrServerClosed) {
			err = errors.Join(err, serveError)
		}
	case err = <-served:
		bot.cancel(nil)
		err = errors.Join(err, server.Close())
	}
	return errors.Join(err, bot.Wait())
}

// readBotSettings loads the CLI settings and fills the default loopback address.
func readBotSettings() (botSettings, error) {
	var settings botSettings
	raw, err := os.ReadFile(botConfigFile)
	if errors.Is(err, os.ErrNotExist) {
		return settings, fmt.Errorf("create %s with, for example, {\"instance\":\"mybot\",\"config\":{\"token\":\"<platform token>\"},\"listen\":%q,\"token\":\"<HTTP token>\"}: %w", botConfigFile, botDefaultListen, err)
	}
	if err != nil {
		return settings, fmt.Errorf("read %s: %w", botConfigFile, err)
	}
	if err := decodeBotJSON(bytes.NewReader(raw), &settings); err != nil {
		return settings, fmt.Errorf("%s: %w", botConfigFile, err)
	}

	if settings.Listen == "" {
		settings.Listen = botDefaultListen
	}
	return settings, nil
}

// printBotEvent writes the event type, SID, sender and text for standalone command-line use.
func printBotEvent(_ context.Context, event *message.Event) error {
	var sender, body string
	if event.Actor != nil {
		sender = event.Actor.ExternalUserID
	}
	switch payload := event.Payload.(type) {
	case *message.CreatedPayload:
		body = payload.Chain.Text()
	case *message.EditedPayload:
		body = payload.Chain.Text()
	default:
		if event.Message != nil {
			body = event.Message.Chain.Text()
		}
	}
	_, err := fmt.Printf("%s session=%q sender=%q text=%q\n", event.Type, event.Session, sender, body)
	return err
}
