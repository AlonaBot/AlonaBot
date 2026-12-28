package adapter

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/debugapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/wire"
	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/AlonaBot/sdk/message"
)

const (
	botSendPath       = "/send"
	botOperationsPath = "/operations"
	botCallPath       = "/call"
)

// Handler serves the bot API and adapter callbacks under the mount root.
//
//	mux.Handle("/bot/", http.StripPrefix("/bot", bot.Handler(apiToken)))
//
// POST /send, GET /operations and POST /call require an Authorization bearer
// token. An empty token disables all three endpoints. GET /operations and
// POST /call use the contracts/debugapi structures and list the adapter's frozen
// platform actions. Component routes use their request conditions with WebUI and OwnPage false.
//
// Core places adapter routes under /plugins/<component-id>. Here the same
// registered paths start at the mount root, such as /ws/<instance> for OneBot 11
// and /webhook/<instance> for QQ.
//
// See https://alonabot.github.io/en/docs/advanced/http#urls-authentication-and-admin-grants.
func (b *Bot) Handler(token string) http.Handler {
	api := []registry.HTTPRoute{
		{Method: http.MethodPost, Path: botSendPath, Handler: http.HandlerFunc(b.httpSend)},
		{Method: http.MethodGet, Path: botOperationsPath, Handler: http.HandlerFunc(b.httpOperations)},
		{Method: http.MethodPost, Path: botCallPath, Handler: http.HandlerFunc(b.httpCall)},
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. Reserve the API paths and enforce their credential before dispatch.
		route, apiPath := registry.MatchHTTP(api, r.Method, r.URL.Path)
		if apiPath {
			credential, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if token == "" || !bearer || subtle.ConstantTimeCompare([]byte(credential), []byte(token)) != 1 {
				http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
				return
			}
			if route == nil {
				http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
				return
			}
		} else {
			// 2. Match component routes, keeping the writer available for upgrades.
			var pathExists bool
			route, pathExists = registry.MatchHTTP(b.routes, r.Method, r.URL.Path)
			switch {
			case !pathExists:
				http.NotFound(w, r)
				return
			case route == nil:
				http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
				return
			}
		}

		ctx, finish, safe := b.begin(r.Context())
		if safe != nil {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		defer finish()
		request := r.WithContext(ctx)
		if !apiPath {
			request.Header = r.Header.Clone()
			request.Trailer = r.Trailer.Clone()
			wire.StripHTTPIdentity(r, request)
			if route.Permission.HasChecks() {
				for _, value := range r.Header.Values("Authorization") {
					scheme, credential, _ := strings.Cut(strings.TrimSpace(value), " ")
					if strings.EqualFold(scheme, "Bearer") && token != "" && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(credential)), []byte(token)) == 1 {
						continue
					}
					request.Header.Add("Authorization", value)
				}
			}
			if !route.Admit(w, request, false, false) {
				return
			}
		}
		route.Handler.ServeHTTP(w, request)
	})
}

// checkBotRoutes reports adapter declarations that would be shadowed by a built-in API path.
func checkBotRoutes(routes []registry.HTTPRoute) error {
	var failures []error
	for _, route := range routes {
		if slices.Contains([]string{botSendPath, botOperationsPath, botCallPath}, route.Path) {
			failures = append(failures, fmt.Errorf("http route %s %q uses a reserved bot api path", route.Method, route.Path))
		}
	}
	return errors.Join(failures...)
}

// httpSend decodes a text request and returns the receipt and any platform failure.
func (b *Bot) httpSend(w http.ResponseWriter, r *http.Request) {
	var request struct {
		To   string `json:"to"`
		Text string `json:"text"`
	}
	var response struct {
		Result *message.SendResult `json:"result,omitempty"`
		Error  *debugapi.Error     `json:"error,omitempty"`
	}
	if err := decodeBotJSON(r.Body, &request); err != nil {
		response.Error = debugError(errcode.InvalidArgument.New(err.Error()), nil)
		writeBotJSON(w, http.StatusBadRequest, response)
		return
	}

	receipt, err := b.sendContent(r.Context(), request.To, message.Text(request.Text))
	status := http.StatusOK
	if err != nil {
		status = http.StatusBadGateway
		if errcode.Of(err) == errcode.InvalidArgument {
			status = http.StatusBadRequest
		}
	}
	response.Result, response.Error = receipt, debugError(err, nil)
	writeBotJSON(w, status, response)
}

// decodeBotJSON reads one JSON value and rejects unknown fields and trailing content.
func decodeBotJSON(body io.Reader, target any) error {
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode JSON: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return fmt.Errorf("read end of JSON: %w", err)
		}
		return errors.New("expected one JSON object")
	}
	return nil
}

// writeBotJSON encodes the API response before writing its HTTP status and JSON body.
func writeBotJSON(w http.ResponseWriter, status int, value any) {
	raw, err := json.Marshal(value)
	if err != nil {
		slog.Error("The standalone bot could not encode an HTTP response", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(raw); err != nil {
		slog.Debug("The standalone bot could not write an HTTP response", "error", err)
	}
}
