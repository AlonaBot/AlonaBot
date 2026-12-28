// Package adminclient 解析本地管理连接并发送请求。
package adminclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/AlonaBot/AlonaBot/internal/cli/internal/exit"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/sdk/debug"
	"github.com/spf13/cobra"
)

// Options 保存当前命令的管理端连接参数。
type Options struct {
	DataDir  string
	AdminURL string
}

// Client 复用已解析的连接和凭据。
type Client struct {
	host  string
	base  *url.URL
	token string
}

// BindPersistent 在父命令登记持久管理连接参数，供其自身与全部子命令复用。
func (o *Options) BindPersistent(command *cobra.Command) {
	flags := command.PersistentFlags()
	flags.StringVar(&o.DataDir, "data-dir", "data", "Core data directory (settings and persistent credentials)")
	flags.StringVar(&o.AdminURL, "admin-url", "", "Local Core connection URL (default: listen in core_config.json)")
}

// BindFlags 在单条命令登记本地管理连接参数。
func (o *Options) BindFlags(command *cobra.Command) {
	flags := command.Flags()
	flags.StringVar(&o.DataDir, "data-dir", "data", "Core data directory (settings and persistent credentials)")
	flags.StringVar(&o.AdminURL, "admin-url", "", "Local Core connection URL (default: listen in core_config.json)")
}

// Call 调用指定管理端点，成功时将响应 JSON 写到命令输出；连接或服务端错误标记为 exit.Failure。
func (o *Options) Call(cmd *cobra.Command, method, path string, body any) error {
	client, err := o.Connect(true)
	if err != nil {
		return err
	}
	result, err := client.Request(cmd.Context(), method, path, body)
	if err != nil {
		return exit.Fail(err)
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(result))
	return exit.Fail(err)
}

// Connect 按 CLI 参数和本地默认位置解析管理连接及凭据。
func (o *Options) Connect(required bool) (*Client, error) {
	// 1. 读取数据目录的监听配置与 base_url；缺失文件时沿用 Core 默认值。
	defaults := settings.Defaults()
	configuration := struct {
		Listen  string `json:"listen"`
		BaseURL string `json:"base_url"`
	}{defaults.Listen, defaults.BaseURL}
	content, err := os.ReadFile(filepath.Join(o.DataDir, settings.FileName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read Core settings: %w", err)
	}
	if err == nil {
		if err := json.Unmarshal(content, &configuration); err != nil {
			return nil, fmt.Errorf("read Core settings: %w", err)
		}
	}

	expand := func(value string) (string, error) {
		if strings.HasPrefix(value, "${") && strings.HasSuffix(value, "}") {
			name := strings.TrimSuffix(strings.TrimPrefix(value, "${"), "}")
			result, ok := os.LookupEnv(name)
			if !ok {
				return "", fmt.Errorf("environment variable %s is not set", name)
			}
			return result, nil
		}
		return value, nil
	}

	// 2. base_url 提供请求 Host；本机 URL 决定实际连接地址。
	controlled, err := expand(configuration.BaseURL)
	if err != nil {
		return nil, err
	}
	controlledURL, err := url.Parse(controlled)
	if err != nil || controlledURL.Host == "" {
		return nil, errors.New("base_url must be an absolute URL")
	}

	address := o.AdminURL
	if address == "" {
		listen, err := expand(configuration.Listen)
		if err != nil {
			return nil, err
		}
		host, port, err := net.SplitHostPort(listen)
		if err != nil {
			return nil, fmt.Errorf("read local management listen address: %w", err)
		}
		if host == "" || net.ParseIP(host).IsUnspecified() {
			host = "127.0.0.1"
		}
		address = "http://" + net.JoinHostPort(host, port)
	}
	base, err := url.Parse(address)
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, errors.New("admin URL must be an absolute HTTP(S) URL without credentials, query or fragment")
	}
	hostname := strings.TrimSuffix(base.Hostname(), ".")
	if !strings.EqualFold(hostname, "localhost") && !net.ParseIP(hostname).IsLoopback() {
		return nil, errors.New("admin URL must be local; use ssh or docker exec for remote Core")
	}

	// 3. 读取同一数据目录的管理凭据，并按调用方要求核对是否必需。
	content, err = os.ReadFile(filepath.Join(o.DataDir, "admin_token"))
	if err != nil && (required || !errors.Is(err, os.ErrNotExist)) {
		return nil, fmt.Errorf("read admin token; run admin token reset if missing: %w", err)
	}
	token := strings.TrimSpace(string(content))
	if required && token == "" {
		return nil, errors.New("admin token file is empty; run admin token reset")
	}

	return &Client{base: base, host: controlledURL.Host, token: token}, nil
}

// Request 读完并关闭管理响应，将请求失败交还命令。
func (c *Client) Request(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	response, err := c.Open(ctx, method, path, body)
	if err != nil {
		return nil, err
	}
	raw, readErr := io.ReadAll(response.Body)
	if err := errors.Join(readErr, response.Body.Close()); err != nil {
		return nil, fmt.Errorf("read management response: %w", err)
	}
	if !json.Valid(raw) {
		return nil, errors.New("management API returned invalid JSON")
	}
	return json.RawMessage(bytes.TrimSpace(raw)), nil
}

// Open 发送带管理认证的 HTTP 请求，由调用方关闭返回的响应体。
func (c *Client) Open(ctx context.Context, method, path string, body any) (*http.Response, error) {
	// 1. 编码请求体并按管理客户端配置绑定 URL、Host 和认证头。
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode management request: %w", err)
		}
		reader = bytes.NewReader(raw)
	}

	address := *c.base
	endpoint, err := url.Parse(path)
	if err != nil {
		return nil, fmt.Errorf("parse management path: %w", err)
	}
	address.Path = strings.TrimSuffix(address.Path, "/") + endpoint.Path
	address.RawQuery = endpoint.RawQuery

	request, err := http.NewRequestWithContext(ctx, method, address.String(), reader)
	if err != nil {
		return nil, err
	}
	request.Host = c.host
	request.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	// 2. 发出请求并保留原端点的响应；成功时由调用方读、关响应体。
	client := *http.DefaultClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("request management API: %w", err)
	}
	if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
		return response, nil
	}

	// 3. 读取并关闭失败响应，保留跳转地址或管理 API 返回的错误信息。
	raw, readErr := io.ReadAll(response.Body)
	if err := errors.Join(readErr, response.Body.Close()); err != nil {
		return nil, fmt.Errorf("read management response: %w", err)
	}
	if response.StatusCode >= http.StatusMultipleChoices && response.StatusCode < http.StatusBadRequest {
		return nil, fmt.Errorf("management API %s: redirect to %q refused", response.Status, response.Header.Get("Location"))
	}

	var detail struct {
		Code        string   `json:"code"`
		SafeMessage string   `json:"safe_message"`
		Affected    []string `json:"affected"`
	}
	if err := json.Unmarshal(raw, &detail); err != nil {
		return nil, fmt.Errorf("management API %s: %s", response.Status, string(raw))
	}
	if detail.Affected != nil {
		return nil, fmt.Errorf("confirmation required: %s; retry with --yes", strings.Join(detail.Affected, ", "))
	}
	return nil, fmt.Errorf("%s: %s", detail.Code, detail.SafeMessage)
}

// Debug 连接与管理命令共用的调试端点。
func (options *Options) Debug() (*debug.Client, error) {
	c, err := options.Connect(true)
	if err != nil {
		return nil, err
	}
	return &debug.Client{URL: c.base.String(), Host: c.host, Token: c.token}, nil
}
