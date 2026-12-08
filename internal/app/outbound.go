package app

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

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
