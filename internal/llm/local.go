package llm

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// proxyFor is how the HTTP client picks a proxy (HTTPS_PROXY, NO_PROXY...).
var proxyFor = http.ProxyFromEnvironment

// Locality returns the report line for an endpoint on this machine or a
// private network, or "" for anything else. Only "localhost" and literal
// loopback or private addresses count (127/8, ::1, 10/8, 172.16/12,
// 192.168/16, fc00::/7): a hostname is not resolved, since the claim must
// hold without trusting DNS. A request that would go through a proxy is
// not claimed local either: the proxy sees it.
func Locality(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return ""
	}
	if !isLocalHost(u.Hostname()) {
		return ""
	}
	if pu, err := proxyFor(&http.Request{URL: u}); err == nil && pu != nil {
		return "LLM: model at " + u.Host + " reached through proxy " + pu.Host + ", which sees the masked report."
	}
	return "LLM: local model at " + u.Host + ", nothing left your network."
}

func isLocalHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate())
}
