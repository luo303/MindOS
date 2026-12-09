package mcp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/net/idna"
)

const (
	maxEndpointBytes = 2048
	maxResponseBytes = 1 << 20
	operationTimeout = 30 * time.Second
	dialTimeout      = 8 * time.Second
)

var (
	ErrInvalidEndpoint    = errors.New("invalid MCP HTTPS endpoint")
	ErrDestinationBlocked = errors.New("MCP destination is not public")
	ErrRedirect           = errors.New("MCP redirects are not allowed")
	ErrResponseLimit      = errors.New("MCP response exceeds limit")
	ErrAuthentication     = errors.New("MCP authentication rejected")
	ErrUnauthorized       = fmt.Errorf("MCP access token rejected: %w", ErrAuthentication)
	ErrRateLimited        = errors.New("MCP rate limit reached")
	ErrUnavailable        = errors.New("MCP endpoint or protocol unavailable")
)

var dnsName = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

var reservedIPv4 = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("168.63.129.16/32"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"),
	netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.175.48.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

var publicIPv6 = netip.MustParsePrefix("2000::/3")

var reservedIPv6 = []netip.Prefix{
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2620:4f:8000::/48"),
	netip.MustParsePrefix("3fff::/20"),
}

func NormalizeEndpoint(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > maxEndpointBytes || strings.Contains(raw, "#") {
		return "", ErrInvalidEndpoint
	}
	endpoint, err := url.Parse(raw)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.Opaque != "" ||
		endpoint.User != nil || endpoint.ForceQuery || endpoint.RawQuery != "" {
		return "", ErrInvalidEndpoint
	}
	host, port := endpoint.Hostname(), endpoint.Port()
	if port != "" && port != "443" || strings.HasSuffix(endpoint.Host, ":") {
		return "", ErrInvalidEndpoint
	}
	if address, err := netip.ParseAddr(host); err == nil {
		if !isPublicAddress(address) {
			return "", ErrDestinationBlocked
		}
		host = address.Unmap().String()
		if address.Unmap().Is6() {
			host = "[" + host + "]"
		}
	} else {
		host, err = idna.Lookup.ToASCII(strings.ToLower(strings.TrimSuffix(host, ".")))
		if err != nil || len(host) > 253 || !dnsName.MatchString(host) {
			return "", ErrInvalidEndpoint
		}
		if strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") ||
			strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".home.arpa") {
			return "", ErrDestinationBlocked
		}
	}
	endpoint.Host = host
	if endpoint.Path == "" {
		endpoint.Path = "/"
	}
	return endpoint.String(), nil
}

func isPublicAddress(address netip.Addr) bool {
	if address.Zone() != "" {
		return false
	}
	address = address.Unmap()
	if !address.IsGlobalUnicast() || address.IsPrivate() {
		return false
	}
	reserved := reservedIPv4
	if address.Is6() {
		if !publicIPv6.Contains(address) {
			return false
		}
		reserved = reservedIPv6
	}
	for _, prefix := range reserved {
		if prefix.Contains(address) {
			return false
		}
	}
	return true
}

type Client struct {
	lookup    func(context.Context, string) ([]netip.Addr, error)
	dial      func(context.Context, string, string) (net.Conn, error)
	tlsConfig *tls.Config
}

func (client *Client) dialPublic(ctx context.Context, network, target string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	host, port, err := net.SplitHostPort(target)
	if err != nil || port != "443" {
		return nil, ErrDestinationBlocked
	}
	var addresses []netip.Addr
	if address, err := netip.ParseAddr(host); err == nil {
		addresses = []netip.Addr{address}
	} else {
		lookup := client.lookup
		if lookup == nil {
			lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
				return net.DefaultResolver.LookupNetIP(ctx, "ip", host+".")
			}
		}
		addresses, err = lookup(ctx, host)
		if err != nil || len(addresses) == 0 {
			return nil, ErrUnavailable
		}
	}
	for _, address := range addresses {
		if !isPublicAddress(address) {
			return nil, ErrDestinationBlocked
		}
	}
	dial := client.dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	for _, address := range addresses {
		var conn net.Conn
		conn, err = dial(ctx, network, net.JoinHostPort(address.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, err
}

func (client *Client) newHTTPClient(endpoint, token string) (*http.Client, *http.Transport) {
	transport := client.publicTransport()
	return &http.Client{
		Timeout: operationTimeout,
		Transport: &restrictedTransport{
			endpoint: endpoint,
			token:    token,
			base:     transport,
		},
		CheckRedirect: rejectRedirect,
	}, transport
}

func (client *Client) publicTransport() *http.Transport {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if client.tlsConfig != nil {
		tlsConfig = client.tlsConfig.Clone()
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	return &http.Transport{
		DialContext:            client.dialPublic,
		Protocols:              protocols,
		TLSClientConfig:        tlsConfig,
		TLSHandshakeTimeout:    dialTimeout,
		ResponseHeaderTimeout:  operationTimeout,
		IdleConnTimeout:        operationTimeout,
		MaxResponseHeaderBytes: 64 << 10,
	}
}

func rejectRedirect(*http.Request, []*http.Request) error { return ErrRedirect }

// OAuthHTTPClient shares the public dial policy and response limits of MCP.
// OAuth uses distinct metadata and token endpoints and manages its own headers.
func (client *Client) OAuthHTTPClient() *http.Client {
	return &http.Client{
		Timeout: operationTimeout, Transport: oauthTransport{base: client.publicTransport()}, CheckRedirect: rejectRedirect,
	}
}

type oauthTransport struct{ base http.RoundTripper }

func (transport oauthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	endpoint := *req.URL
	endpoint.RawQuery, endpoint.ForceQuery = "", false
	if _, err := NormalizeEndpoint(endpoint.String()); err != nil || (req.Method != http.MethodGet && req.Method != http.MethodPost) {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, ErrDestinationBlocked
	}
	req = req.Clone(req.Context())
	req.GetBody = nil
	req.Header.Del("Cookie")
	req.Header.Del("Idempotency-Key")
	req.Header.Del("X-Idempotency-Key")
	resp, err := transport.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.ContentLength > maxResponseBytes {
		_ = resp.Body.Close()
		return nil, ErrResponseLimit
	}
	resp.Body = &boundedBody{ReadCloser: resp.Body, remaining: maxResponseBytes}
	return resp, nil
}

type restrictedTransport struct {
	endpoint string
	token    string
	base     http.RoundTripper
}

func (transport *restrictedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.String() != transport.endpoint || (req.Method != http.MethodPost && req.Method != http.MethodDelete) {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, ErrDestinationBlocked
	}
	req = req.Clone(req.Context())
	req.GetBody = nil
	req.Header.Del("Idempotency-Key")
	req.Header.Del("X-Idempotency-Key")
	req.Header.Del("Cookie")
	req.Header.Del("Authorization")
	if transport.token != "" {
		req.Header.Set("Authorization", "Bearer "+transport.token)
	}
	resp, err := transport.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	var rejection error
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		rejection = ErrRedirect
	case resp.StatusCode == http.StatusUnauthorized:
		rejection = ErrUnauthorized
	case resp.StatusCode == http.StatusForbidden:
		rejection = ErrAuthentication
	case resp.StatusCode == http.StatusTooManyRequests:
		rejection = ErrRateLimited
	case req.Method == http.MethodDelete && resp.StatusCode >= 400 &&
		resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed:
		rejection = ErrUnavailable
	case resp.ContentLength > maxResponseBytes:
		rejection = ErrResponseLimit
	}
	if rejection != nil {
		_ = resp.Body.Close()
		return nil, rejection
	}
	limitHit, _ := req.Context().Value(responseLimitKey{}).(*atomic.Bool)
	resp.Body = &boundedBody{ReadCloser: resp.Body, remaining: maxResponseBytes, limitHit: limitHit}
	return resp, nil
}

type responseLimitKey struct{}

type boundedBody struct {
	io.ReadCloser
	remaining int
	limitHit  *atomic.Bool
}

func (body *boundedBody) Read(buffer []byte) (int, error) {
	if len(buffer) == 0 {
		return 0, nil
	}
	if body.remaining > 0 {
		count, err := body.ReadCloser.Read(buffer[:min(len(buffer), body.remaining)])
		body.remaining -= count
		return count, err
	}
	var extra [1]byte
	if count, err := body.ReadCloser.Read(extra[:]); count == 0 {
		return 0, err
	}
	if body.limitHit != nil {
		body.limitHit.Store(true)
	}
	return 0, ErrResponseLimit
}
