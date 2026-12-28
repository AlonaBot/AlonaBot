package app

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"runtime/debug"
	"strings"
)

// applyStartupEnvironment 更新进程代理变量，捕获组件继承值并应用 Core 内存调优。
func (s *startup) applyStartupEnvironment() error {
	// 1. 先写入代理覆盖，再读取组件将继承的值。
	if s.configuration.Proxy != "" && !s.options.Embedded {
		for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY"} {
			if err := os.Setenv(name, s.configuration.Proxy); err != nil {
				return fmt.Errorf("set %s: %w", name, err)
			}
		}
	}
	s.environment = make(map[string]string)
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
		value, exists := os.LookupEnv(name)
		if s.options.Embedded && value == "" {
			if lower := os.Getenv(strings.ToLower(name)); lower != "" {
				value, exists = lower, true
			}
		}
		if exists {
			s.environment[name] = value
		}
	}
	if s.options.Embedded && s.configuration.Proxy != "" {
		s.environment["HTTP_PROXY"], s.environment["HTTPS_PROXY"] = s.configuration.Proxy, s.configuration.Proxy
		s.core.httpClient = outboundClient(s.configuration.Proxy, s.environment["NO_PROXY"])
	}

	// 2. 记录调优覆盖来源并应用 Core 内存软限额。
	if len(s.overrides) > 0 {
		attrs := make([]any, 0, len(s.overrides))
		descriptions := make([]string, 0, len(s.overrides))
		for _, override := range s.overrides {
			attrs = append(attrs, slog.Group(override.Name, "value", override.Value, "origin", override.Origin))
			descriptions = append(descriptions, fmt.Sprintf("%s is %s (from %s)", override.Name, override.Value, override.Origin))
		}
		slog.Warn("Tuning parameters overridden: "+strings.Join(descriptions, "; "), attrs...)
	}
	if !s.options.Embedded && s.values.CoreMemorySoftLimit > 0 {
		debug.SetMemoryLimit(s.values.CoreMemorySoftLimit)
	}
	return nil
}

// outboundClient 给嵌入 Core 单独配置出站 transport，保留宿主的 NO_PROXY。
func outboundClient(raw, noProxy string) *http.Client {
	target, _ := url.Parse(raw) // 已通过 Core 配置的 ValidateProxy。
	bypass := strings.Split(strings.ToLower(noProxy), ",")
	transport := &http.Transport{ForceAttemptHTTP2: true}
	if standard, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = standard.Clone()
	}
	transport.Proxy = func(request *http.Request) (*url.URL, error) {
		if bypassProxy(request.URL, bypass) {
			return nil, nil
		}
		return target, nil
	}
	return &http.Client{Transport: transport}
}

// bypassProxy 按 NO_PROXY 的主机、端口、网段和通配规则决定是否直连。
func bypassProxy(address *url.URL, entries []string) bool {
	host, port := strings.ToLower(address.Hostname()), address.Port()
	ip, _ := netip.ParseAddr(host)
	if host == "localhost" || ip.IsLoopback() {
		return true
	}
	if port == "" {
		if address.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	for _, raw := range entries {
		entry := strings.TrimSpace(raw)
		if entry == "*" {
			return true
		}
		if prefix, err := netip.ParsePrefix(entry); err == nil && prefix.Contains(ip) {
			return true
		}
		if name, matchPort, err := net.SplitHostPort(entry); err == nil {
			if matchPort != "" && matchPort != port {
				continue
			}
			entry = name
		}
		if entry == "" {
			continue
		}
		if literal, err := netip.ParseAddr(entry); err == nil {
			if ip == literal {
				return true
			}
			continue
		}
		entry = strings.TrimPrefix(entry, "*")
		if entry == host || strings.HasSuffix(host, "."+strings.TrimPrefix(entry, ".")) {
			return true
		}
	}
	return false
}
