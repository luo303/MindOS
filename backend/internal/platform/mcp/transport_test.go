package mcp

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestNormalizeEndpoint(t *testing.T) {
	for _, raw := range []string{
		"http://example.com/mcp", "https://name:token@example.com/mcp", "https://example.com/mcp?token=x",
		"https://example.com/mcp?", "https://example.com/mcp#", "https://example.com:8443/mcp", "https://localhost/mcp",
		"https://127.0.0.1/mcp", "https://100.64.2.1/mcp", "https://169.254.169.254/mcp", "https://192.0.2.4/mcp",
		"https://192.31.196.1/mcp", "https://192.52.193.1/mcp", "https://192.175.48.1/mcp", "https://[2620:4f:8000::1]/mcp",
		"https://[::1]/mcp", "https://[::ffff:10.0.0.1]/mcp", "https://[fe80::1%25eth0]/mcp",
	} {
		if normalized, err := NormalizeEndpoint(raw); err == nil {
			t.Errorf("accepted %q as %q", raw, normalized)
		}
	}
	for raw, want := range map[string]string{
		"https://EXAMPLE.com:443/mcp": "https://example.com/mcp", "https://example.com": "https://example.com/",
		"https://[2606:4700:4700::1111]/mcp": "https://[2606:4700:4700::1111]/mcp",
	} {
		if got, err := NormalizeEndpoint(raw); err != nil || got != want {
			t.Errorf("NormalizeEndpoint(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
}

func TestResponseByteLimit(t *testing.T) {
	for _, testCase := range []struct {
		name           string
		actual, length int
		wantError      bool
	}{
		{name: "known oversize", actual: 1, length: maxResponseBytes + 1, wantError: true},
		{name: "exact limit", actual: maxResponseBytes, length: maxResponseBytes},
		{name: "streaming oversize", actual: maxResponseBytes + 1, length: -1, wantError: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			transport := &restrictedTransport{endpoint: testEndpoint, base: responseTransport(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK, ContentLength: int64(testCase.length), Request: req,
					Body: io.NopCloser(strings.NewReader(strings.Repeat("x", testCase.actual))),
				}, nil
			})}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, testEndpoint, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := transport.RoundTrip(req)
			if err == nil {
				t.Cleanup(func() { _ = resp.Body.Close() })
				count, readErr := io.Copy(io.Discard, resp.Body)
				if count != maxResponseBytes {
					t.Errorf("read %d bytes, want %d", count, maxResponseBytes)
				}
				err = readErr
			}
			if testCase.wantError && !errors.Is(err, ErrResponseLimit) || !testCase.wantError && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

type responseTransport func(*http.Request) (*http.Response, error)

func (roundTrip responseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return roundTrip(req)
}

func TestOAuthUsesPublicDialPolicy(t *testing.T) {
	client := (&Client{
		lookup: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
		},
		dial: func(context.Context, string, string) (net.Conn, error) {
			t.Error("OAuth attempted to dial a private address")
			return nil, ErrUnavailable
		},
	}).OAuthHTTPClient()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://id.example/.well-known/oauth-authorization-server", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, ErrDestinationBlocked) {
		t.Fatalf("private OAuth destination: %v", err)
	}
}

func TestDialRejectsMixedDNSAnswersAndPinsPublicIP(t *testing.T) {
	var requested []string
	addresses := []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("::ffff:10.0.0.1")}
	dialErr := errors.New("fake dial failure")
	client := &Client{
		lookup: func(_ context.Context, _ string) ([]netip.Addr, error) { return addresses, nil },
		dial: func(_ context.Context, _, address string) (net.Conn, error) {
			requested = append(requested, address)
			return nil, dialErr
		},
	}
	if _, err := client.dialPublic(t.Context(), "tcp", "example.com:443"); !errors.Is(err, ErrDestinationBlocked) || len(requested) != 0 {
		t.Fatalf("mixed DNS answers dialed %v, error = %v", requested, err)
	}
	addresses = addresses[:1]
	if _, err := client.dialPublic(t.Context(), "tcp", "example.com:443"); !errors.Is(err, dialErr) || len(requested) != 1 || requested[0] != "93.184.216.34:443" {
		t.Fatalf("public DNS answer dialed %v, error = %v", requested, err)
	}
}
