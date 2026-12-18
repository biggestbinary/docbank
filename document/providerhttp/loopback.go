package providerhttp

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"time"
)

// loopbackCIDRs are the only destinations a loopback client may dial.
var loopbackCIDRs = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}

// NewLoopbackClient returns a client for a service on this host. The endpoint
// must name localhost or a loopback IP with an explicit port; every connection
// is checked against the loopback ranges, ambient proxies are ignored, and
// redirects are never followed, so no request can leave the machine.
func NewLoopbackClient(endpoint string, timeout time.Duration) (*http.Client, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("loopback endpoint must be an absolute http or https URL")
	}
	host := parsed.Hostname()
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("loopback endpoint must use localhost or a loopback IP")
	}
	port, err := strconv.ParseUint(parsed.Port(), 10, 16)
	if err != nil || port == 0 {
		return nil, errors.New("loopback endpoint requires an explicit port")
	}
	transport, err := NewTransport(EgressPolicy{
		Scheme: parsed.Scheme, Host: host, Port: uint16(port),
		AllowedCIDRs: loopbackCIDRs, ProxyMode: ProxyDisabled,
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("create loopback transport: %w", err)
	}
	return &http.Client{Timeout: timeout, Transport: transport, CheckRedirect: RefuseRedirects}, nil
}
