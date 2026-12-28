// Package debug connects to a running Core with admin credentials to discover and call Adapter operations.
//
// Create a [Client] with the Core base URL and an admin bearer token. Use
// [Client.Instances] to find instance IDs and [Client.Operations] to see each
// instance's operation names, versions and schemas. [Client.Invoke] calls
// an operation. [Client.Inject] observes routing for a standard event.
//
// See [Test a running Core].
//
// [Test a running Core]: https://alonabot.github.io/en/docs/advanced/testing#test-a-running-core
package debug

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/debugapi"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

// Operation describes an operation and its schemas on a running instance.
type Operation = debugapi.Operation

// Call selects an operation and version. Set Instance for an account operation or To to a chat SID.
type Call = debugapi.Call

// Result contains the operation payload, business error and trace ID.
type Result = debugapi.Result

// Error contains a business error returned by Core.
type Error = debugapi.Error

// Client connects to the Core Admin API and may be used concurrently. Set its fields before the first call.
type Client struct {
	URL   string       // Absolute HTTP(S) base URL without embedded credentials, query or fragment.
	Token string       // Core admin bearer token.
	Host  string       // Core Host header behind a reverse proxy. Empty uses the URL's host.
	HTTP  *http.Client // nil uses http.DefaultClient.
}

// Instances returns the Core instance list, including stopped and failed instances.
//
//	client := &debug.Client{URL: "http://127.0.0.1:8080", Token: token}
//	instances, err := client.Instances(ctx)
//
// The result contains the Admin API's JSON instance list.
func (c *Client) Instances(ctx context.Context) (json.RawMessage, error) {
	return c.request(ctx, http.MethodGet, adminapi.Prefix+"/instances", nil)
}

// Operations lists operations on a running instance.
//
//	operations, err := client.Operations(ctx, "tg1", "sdk/message.send")
//
// An empty name returns all operations. A name matches every advertised version.
func (c *Client) Operations(ctx context.Context, instance, name string) ([]Operation, error) {
	raw, err := c.request(ctx, http.MethodGet, adminapi.Prefix+"/debug/adapters/"+url.PathEscape(instance)+"/operations", nil)
	if err != nil {
		return nil, err
	}
	var result []Operation
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	if name != "" {
		filtered := make([]Operation, 0)
		for _, op := range result {
			if op.Name == name {
				filtered = append(filtered, op)
			}
		}
		result = filtered
	}
	return result, nil
}

// Invoke calls an operation and returns its result together with any business error.
//
//	result, err := client.Invoke(ctx, debug.Call{
//		Name: "sdk/message.send", Version: 1, To: "tg1:group:-100123#45",
//		Params: json.RawMessage(`{"chain":{"segments":[{"text":{"text":"hello"}}]}}`),
//	})
//
// Set Instance or To according to the operation scope. Standard operations keep
// their ProtoJSON parameters and payloads. Partial success returns both a
// [Result] and an [Error].
func (c *Client) Invoke(ctx context.Context, call Call) (Result, error) {
	raw, err := c.request(ctx, http.MethodPost, adminapi.Prefix+"/debug/adapters/call", call)
	if err != nil {
		return Result{}, err
	}
	var result Result
	if err := json.Unmarshal(raw, &result); err != nil {
		return result, err
	}
	if result.Error != nil {
		return result, result.Error
	}
	return result, nil
}

// request sends an authenticated HTTP request and preserves server errors.
func (c *Client) request(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	// 1. Build the JSON request and attach admin credentials to the configured Core URL.
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}

	base, err := url.Parse(c.URL)
	if err != nil {
		return nil, err
	}
	if base.Host == "" || base.User != nil || (base.Scheme != "http" && base.Scheme != "https") || base.RawQuery != "" || base.Fragment != "" {
		return nil, fmt.Errorf("debug URL must be an absolute HTTP(S) URL without credentials, query or fragment")
	}

	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(c.URL, "/")+path, reader)
	if err != nil {
		return nil, err
	}
	if c.Host != "" {
		req.Host = c.Host
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	// 2. Send without following redirects, so the request stays at the configured endpoint.
	client := http.DefaultClient
	if c.HTTP != nil {
		client = c.HTTP
	}
	local := *client
	local.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := local.Do(req)
	if err != nil {
		return nil, err
	}

	// 3. Close the body and return the API error or validated JSON.
	raw, readErr := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("debug API %s: %s", response.Status, raw)
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("debug API returned invalid JSON")
	}
	return json.RawMessage(raw), nil
}
