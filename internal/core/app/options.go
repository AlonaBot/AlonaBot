package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/contracts/validate"
	"github.com/AlonaBot/AlonaBot/internal/core/logging"
	"github.com/AlonaBot/AlonaBot/internal/core/settings"
	"github.com/AlonaBot/AlonaBot/internal/shared/tune"
)

// parseStartupOptions 解析本次运行的参数与目录，并捕获代理改写前的重启快照。
func parseStartupOptions(ctx context.Context, options Options) (*startup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	initialEnviron := slices.Clone(options.InitialEnviron)
	if len(initialEnviron) == 0 {
		initialEnviron = os.Environ()
	}
	executablePath := resolveExecutablePath()

	options.ValidateBeforeOpen = options.ValidateBeforeOpen || options.Embedded
	var webUI fs.FS
	switch {
	case len(options.WebUIs) > 1:
		options.Validation = errors.Join(options.Validation, errors.New("WebUI option may only be registered once"))
	case len(options.WebUIs) == 1 && options.WebUIs[0] == nil:
		options.Validation = errors.Join(options.Validation, errors.New("WebUI file system is required"))
	case len(options.WebUIs) == 1:
		webUI = options.WebUIs[0]
	}
	if !options.Embedded && options.LogFormat != nil && *options.LogFormat != string(logging.FormatText) && *options.LogFormat != string(logging.FormatJSON) {
		err := fmt.Errorf("unknown log format %q (want %s or %s)", *options.LogFormat, logging.FormatText, logging.FormatJSON)
		if !options.ValidateBeforeOpen {
			return nil, startupUsage(err)
		}
		options.Validation = errors.Join(options.Validation, err)
		options.LogFormat = nil
	}

	args := options.Args
	if env := os.Getenv("ALONABOT_ARGS"); env != "" {
		args = append([]string{env}, args...)
	}
	values, overrides, err := tune.Parse(args)
	if err != nil {
		if !options.ValidateBeforeOpen {
			return nil, startupUsage(err)
		}
		options.Validation = errors.Join(options.Validation, err)
		values = tune.Defaults() // 只读核对使用缺省日志缓冲，不启动服务。
		overrides = nil
	}
	dir, err := filepath.Abs(options.DataDir)
	if err != nil {
		return nil, err
	}

	return &startup{options: options, dir: dir, initialEnviron: initialEnviron, executablePath: executablePath,
		webUI: webUI, values: values, overrides: overrides}, nil
}

// validateStartupListen 解析 base_url，校验显式监听覆盖并记录容器监听提示的条件。
// base_url 指向本机且端口与原监听端口相同时，端口随 --listen 改变；经反向代理或由宿主指定的地址保持不变。
func (s *startup) validateStartupListen() error {
	baseURL, err := url.Parse(s.configuration.BaseURL)
	if err != nil {
		return fmt.Errorf("parse base_url: %w", err)
	}
	baseIP, _ := netip.ParseAddr(baseURL.Hostname())
	localBaseURL := baseIP.IsLoopback() || strings.EqualFold(strings.TrimSuffix(baseURL.Hostname(), "."), "localhost")
	if override := s.options.Listen; override != nil {
		if err := settings.ValidateListen(*override); err != nil {
			return startupUsage(fmt.Errorf("--listen: %w", err))
		}
		_, previous, _ := net.SplitHostPort(s.configuration.Listen)
		_, port, _ := net.SplitHostPort(*override)
		if localBaseURL && baseURL.Scheme == "http" && baseURL.Port() == previous && port != "0" && s.options.Settings.BaseURL == "" {
			baseURL.Host = net.JoinHostPort(baseURL.Hostname(), port)
			s.configuration.BaseURL = baseURL.String()
		}
		s.configuration.Listen = *override
	}

	hostname, _, _ := net.SplitHostPort(s.configuration.Listen)
	ip, _ := netip.ParseAddr(hostname)
	nonLoopback := !ip.IsLoopback() && !strings.EqualFold(strings.TrimSuffix(hostname, "."), "localhost")
	containerHTTP := os.Getenv("ALONABOT_CONTAINER") == "1" && baseURL.Scheme == "http" && localBaseURL
	explicitPublicListen := s.options.Listen != nil && nonLoopback
	hasTrustedProxy := len(s.configuration.TrustedProxies) != 0
	if explicitPublicListen && baseURL.Scheme != "https" && !hasTrustedProxy && !containerHTTP {
		return startupUsage(errors.New("--listen: non-loopback listen requires HTTPS base_url or trusted_proxies"))
	}

	s.baseURL = baseURL
	s.nonLoopback = nonLoopback
	s.containerHTTP = containerHTTP
	return nil
}

// startupUsage 附加管理入口识别的无效参数错误码。
func startupUsage(err error) error {
	return &validate.Error{Code: pb.ErrorCode_ERROR_CODE_INVALID_ARGUMENT, Message: err.Error()}
}
