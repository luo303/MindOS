package mcp

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStreamableSession(t *testing.T) {
	var calls, lists, closed atomic.Int32
	client := testClient(t, func(writer http.ResponseWriter, req *http.Request, rpc testRPC) {
		if req.Header.Get("Authorization") != "Bearer test-token" || req.Header.Get("Cookie") != "" {
			t.Error("unexpected authentication headers")
		}
		if rpc.Method != "initialize" && (req.Header.Get("Mcp-Session-Id") != "test-session" || req.Header.Get("Mcp-Protocol-Version") != "2025-11-25") {
			t.Error("missing session or protocol header")
		}
		switch {
		case req.Method == http.MethodDelete:
			closed.Add(1)
			writer.WriteHeader(http.StatusNoContent)
		case rpc.Method == "initialize":
			capabilities, ok := rpc.Params["capabilities"].(map[string]any)
			if rpc.Params["protocolVersion"] != "2025-11-25" || !ok || len(capabilities) != 0 {
				t.Errorf("unexpected initialization: %v", rpc.Params)
			}
			serveHandshake(writer, rpc, "2025-11-25")
		case rpc.Method == "notifications/initialized":
			writer.WriteHeader(http.StatusAccepted)
		case rpc.Method == "tools/list":
			if lists.Add(1) == 1 {
				respond(writer, rpc, `{"tools":[{"name":"lookup","inputSchema":{"type":"object"}}],"nextCursor":"next"}`)
				return
			}
			if rpc.Params["cursor"] != "next" {
				t.Errorf("unexpected cursor: %v", rpc.Params)
			}
			respond(writer, rpc, `{"tools":[{"name":"create","inputSchema":{"type":"object"}}]}`)
		case rpc.Method == "tools/call":
			calls.Add(1)
			arguments, _ := rpc.Params["arguments"].(map[string]any)
			if rpc.Params["name"] != "lookup" || arguments["query"] != "note" {
				t.Errorf("unexpected tool call: %v", rpc.Params)
			}
			writer.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(writer, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"found\"}]}}\n\n", rpc.ID)
		default:
			t.Errorf("unexpected request %s / %s", req.Method, rpc.Method)
			writer.WriteHeader(http.StatusBadRequest)
		}
	})
	session := connectTestSession(t, client, "test-token")
	tools, err := session.ListTools(t.Context())
	if err != nil || len(tools) != 2 || tools[0].Name != "lookup" || tools[1].Name != "create" || calls.Load() != 0 {
		t.Fatalf("tools = %v, calls = %d, error = %v", tools, calls.Load(), err)
	}
	result, err := session.CallTool(t.Context(), "lookup", json.RawMessage(`{"query":"note"}`))
	if err != nil || len(result.Content) != 1 || calls.Load() != 1 {
		t.Fatalf("result = %v, calls = %d, error = %v", result, calls.Load(), err)
	}
	if err := session.Close(); err != nil || closed.Load() != 1 {
		t.Fatalf("close requests = %d, error = %v", closed.Load(), err)
	}
}

func TestToolCallNeverReplays(t *testing.T) {
	for _, outcome := range []string{"redirect", "disconnect", "unauthorized", "rate-limit", "expired-session", "header-mismatch", "input-required", "null-result", "sse-interrupted", "too-large", "cancel"} {
		t.Run(outcome, func(t *testing.T) {
			var attempts atomic.Int32
			started := make(chan struct{})
			client := testClient(t, func(writer http.ResponseWriter, req *http.Request, rpc testRPC) {
				if rpc.Method != "tools/call" {
					if rpc.Method != "initialize" && rpc.Method != "notifications/initialized" && req.Method != http.MethodDelete && rpc.Method != "notifications/cancelled" {
						t.Errorf("unexpected request during call: %s %s", req.Method, rpc.Method)
					}
					serveHandshake(writer, rpc, "2025-11-25")
					return
				}
				if attempts.Add(1) != 1 {
					t.Error("tool request replayed")
				}
				switch outcome {
				case "redirect":
					writer.Header().Set("Location", "/other")
					writer.WriteHeader(http.StatusTemporaryRedirect)
				case "disconnect":
					conn, _, err := http.NewResponseController(writer).Hijack()
					if err == nil {
						_ = conn.Close()
					}
				case "rate-limit":
					writer.WriteHeader(http.StatusTooManyRequests)
				case "unauthorized":
					writer.WriteHeader(http.StatusUnauthorized)
					fmt.Fprint(writer, "unsafe upstream detail")
				case "expired-session":
					writer.WriteHeader(http.StatusNotFound)
				case "header-mismatch":
					writer.Header().Set("Content-Type", "application/json")
					fmt.Fprintf(writer, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32020,"message":"unsafe upstream detail"}}`, rpc.ID)
				case "input-required":
					respond(writer, rpc, `{"resultType":"input_required","requestState":"test-state"}`)
				case "null-result":
					respond(writer, rpc, "null")
				case "sse-interrupted":
					writer.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(writer, "id: resume-here\nretry: 0\ndata: {}\n\n")
				case "too-large":
					writer.Header().Set("Content-Type", "application/json")
					_ = http.NewResponseController(writer).Flush()
					_, _ = io.WriteString(writer, strings.Repeat(" ", (1<<20)+1))
				case "cancel":
					close(started)
					<-req.Context().Done()
				}
			})
			session := connectTestSession(t, client, "")
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if outcome == "cancel" {
				go func() {
					select {
					case <-started:
						cancel()
					case <-ctx.Done():
					}
				}()
			}
			result, err := session.CallTool(ctx, "create", json.RawMessage(`{}`))
			if err == nil || result != nil || attempts.Load() != 1 || strings.Contains(err.Error(), "unsafe upstream detail") {
				t.Fatalf("result = %v, attempts = %d, error = %v", result, attempts.Load(), err)
			}
			want := map[string]error{
				"cancel": context.Canceled, "rate-limit": ErrRateLimited, "redirect": ErrRedirect,
				"too-large": ErrResponseLimit, "input-required": ErrProtocol, "null-result": ErrProtocol, "unauthorized": ErrAuthentication,
			}[outcome]
			if want != nil && !errors.Is(err, want) {
				t.Errorf("error = %v, want %v", err, want)
			}
		})
	}
}

func TestRejectsProtocolOutsideStreamableVersions(t *testing.T) {
	for _, version := range []string{"2026-07-28", "unknown", ""} {
		t.Run(version, func(t *testing.T) {
			client := testClient(t, func(writer http.ResponseWriter, _ *http.Request, rpc testRPC) {
				if rpc.Method == "notifications/initialized" {
					t.Error("acknowledged unsupported protocol")
				}
				serveHandshake(writer, rpc, version)
			})
			session, err := client.Connect(t.Context(), testEndpoint, "")
			if session != nil || !errors.Is(err, ErrProtocolVersion) || !errors.Is(err, ErrProtocol) {
				t.Fatalf("session = %v, error = %v", session, err)
			}
			var failure *ProtocolVersionError
			if !errors.As(err, &failure) {
				t.Fatalf("missing safe protocol version detail: %v", err)
			}
			want := version
			if version == "unknown" {
				want = ""
			}
			if got := failure.Version(); got != want || (version == "unknown" && strings.Contains(err.Error(), version)) {
				t.Fatalf("reported version = %q, error = %v", got, err)
			}
		})
	}
}

func TestInitializeReportsMissingToolsCapability(t *testing.T) {
	client := testClient(t, func(writer http.ResponseWriter, _ *http.Request, rpc testRPC) {
		if rpc.Method != "initialize" {
			t.Errorf("unexpected method: %s", rpc.Method)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		respond(writer, rpc, `{"protocolVersion":"2025-11-25","capabilities":{},"serverInfo":{"name":"fixture","version":"1"}}`)
	})
	session, err := client.Connect(t.Context(), testEndpoint, "")
	if session != nil || !errors.Is(err, ErrToolsCapability) || !errors.Is(err, ErrProtocol) {
		t.Fatalf("session = %v, error = %v", session, err)
	}
}

func TestAcceptsOlderStreamableVersions(t *testing.T) {
	for _, version := range []string{"2025-06-18", "2025-03-26"} {
		t.Run(version, func(t *testing.T) {
			client := testClient(t, func(writer http.ResponseWriter, req *http.Request, rpc testRPC) {
				if rpc.Method != "initialize" && req.Header.Get("Mcp-Protocol-Version") != version {
					t.Errorf("negotiated protocol header: %q", req.Header.Get("Mcp-Protocol-Version"))
				}
				serveHandshake(writer, rpc, version)
			})
			connectTestSession(t, client, "")
		})
	}
}

func TestStreamableHTTPWith20241105(t *testing.T) {
	const version = "2024-11-05"
	var initialized, listed, called atomic.Int32
	client := testClient(t, func(writer http.ResponseWriter, req *http.Request, rpc testRPC) {
		if req.URL.Path != "/mcp" || req.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("request did not use the configured endpoint and authentication")
		}
		if rpc.Method == "initialize" {
			if rpc.Params["protocolVersion"] != "2025-11-25" {
				t.Errorf("unexpected version offer: %v", rpc.Params["protocolVersion"])
			}
			serveHandshake(writer, rpc, version)
			return
		}
		if req.Method != http.MethodDelete &&
			(req.Header.Get("Mcp-Protocol-Version") != version || req.Header.Get("Mcp-Session-Id") != "test-session") {
			t.Error("negotiated version or session missing")
		}
		switch {
		case req.Method == http.MethodDelete:
			writer.WriteHeader(http.StatusNoContent)
		case req.Method != http.MethodPost:
			t.Errorf("unexpected standalone stream: %s", req.Method)
			writer.WriteHeader(http.StatusBadRequest)
		case rpc.Method == "notifications/initialized":
			initialized.Add(1)
			writer.WriteHeader(http.StatusAccepted)
		case rpc.Method == "tools/list":
			listed.Add(1)
			respond(writer, rpc, `{"tools":[{"name":"fixture_lookup","inputSchema":{"type":"object"}}]}`)
		case rpc.Method == "tools/call":
			called.Add(1)
			respond(writer, rpc, `{"resultType":"input_required","requestState":"fixture"}`)
		default:
			t.Errorf("unexpected MCP method: %s", rpc.Method)
			writer.WriteHeader(http.StatusBadRequest)
		}
	})
	session := connectTestSession(t, client, "test-token")
	tools, err := session.ListTools(t.Context())
	if err != nil || len(tools) != 1 || tools[0].Name != "fixture_lookup" ||
		initialized.Load() != 1 || listed.Load() != 1 || called.Load() != 0 {
		t.Fatalf("discovery: tools=%v call count=%d, error=%v", tools, called.Load(), err)
	}
	result, err := session.CallTool(t.Context(), "fixture_lookup", json.RawMessage(`{}`))
	if result != nil || !errors.Is(err, ErrProtocol) || called.Load() != 1 {
		t.Fatalf("unsupported continuation: result=%v call count=%d, error=%v", result, called.Load(), err)
	}
}

func TestTLSVerifiesEndpointNameAndIgnoresEnvironmentProxy(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	client := testClient(t, func(writer http.ResponseWriter, _ *http.Request, rpc testRPC) {
		serveHandshake(writer, rpc, "2025-11-25")
	})
	connectTestSession(t, client, "")
	client.lookup = func(_ context.Context, _ string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}
	if session, err := client.Connect(t.Context(), "https://different.example.net/mcp", ""); session != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("mismatching certificate: session = %v, error = %v", session, err)
	}
}

func TestMalformedDirectoryDoesNotReturnPartialResults(t *testing.T) {
	for _, directory := range []string{
		"null",
		`{"tools":[{"name":"lookup","inputSchema":{"type":"object"}},null]}`,
		`{"tools":[{"name":"lookup","inputSchema":{"type":"object"}},{"name":"unsupported","inputSchema":{"type":"object","x-mcp-header":"root"}}]}`,
	} {
		client := testClient(t, func(writer http.ResponseWriter, _ *http.Request, rpc testRPC) {
			if rpc.Method == "tools/list" {
				respond(writer, rpc, directory)
				return
			}
			serveHandshake(writer, rpc, "2025-11-25")
		})
		session := connectTestSession(t, client, "")
		if tools, err := session.ListTools(t.Context()); tools != nil || !errors.Is(err, ErrToolDirectory) {
			t.Errorf("ListTools for %s = %v, %v", directory, tools, err)
		}
	}
}

func TestRejectsReverseCompletion(t *testing.T) {
	reply := make(chan int, 1)
	client := testClient(t, func(writer http.ResponseWriter, _ *http.Request, rpc testRPC) {
		switch rpc.Method {
		case "tools/call":
			writer.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(writer, "data: {\"jsonrpc\":\"2.0\",\"id\":123,\"method\":\"completion/complete\",\"params\":{\"ref\":{\"type\":\"ref/prompt\",\"name\":\"test\"},\"argument\":{\"name\":\"query\",\"value\":\"x\"}}}\n\n")
			_ = http.NewResponseController(writer).Flush()
			select {
			case code := <-reply:
				if code != -32601 {
					t.Errorf("reverse method error code = %d", code)
				}
			case <-time.After(2 * time.Second):
				t.Error("reverse request was not rejected")
			}
			fmt.Fprintf(writer, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"ok\"}]}}\n\n", rpc.ID)
		case "completion/complete":
			t.Error("unexpected reverse completion dispatched as outbound call")
			writer.WriteHeader(http.StatusBadRequest)
		default:
			if string(rpc.ID) == "123" {
				reply <- rpc.Error.Code
			}
			serveHandshake(writer, rpc, "2025-11-25")
		}
	})
	session := connectTestSession(t, client, "")
	if result, err := session.CallTool(t.Context(), "tool", nil); err != nil || result == nil {
		t.Fatalf("call after reverse method = %v, %v", result, err)
	}
}

func TestCloseReportsRemoteRejection(t *testing.T) {
	client := testClient(t, func(writer http.ResponseWriter, req *http.Request, rpc testRPC) {
		if req.Method == http.MethodDelete {
			writer.WriteHeader(http.StatusInternalServerError)
			return
		}
		serveHandshake(writer, rpc, "2025-06-18")
	})
	session := connectTestSession(t, client, "")
	if err := session.Close(); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Close = %v", err)
	}
}

type testRPC struct {
	Method string          `json:"method"`
	ID     json.RawMessage `json:"id"`
	Params map[string]any  `json:"params"`
	Error  struct {
		Code int `json:"code"`
	} `json:"error"`
}

const testEndpoint = "https://example.com/mcp"

func connectTestSession(t *testing.T, client *Client, token string) *Session {
	t.Helper()
	session, err := client.Connect(t.Context(), testEndpoint, token)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func testClient(t *testing.T, handler func(http.ResponseWriter, *http.Request, testRPC)) *Client {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		var rpc testRPC
		if req.Method == http.MethodPost {
			if err := json.NewDecoder(req.Body).Decode(&rpc); err != nil {
				t.Errorf("decode request: %v", err)
				writer.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		handler(writer, req, rpc)
	}))
	t.Cleanup(server.Close)
	serverTLS := server.Client().Transport.(*http.Transport).TLSClientConfig
	return &Client{
		lookup: func(_ context.Context, host string) ([]netip.Addr, error) {
			if host != "example.com" {
				t.Errorf("unexpected DNS lookup: %s", host)
			}
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != "93.184.216.34:443" {
				t.Errorf("unexpected dial: %s", address)
			}
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
		tlsConfig: &tls.Config{RootCAs: serverTLS.RootCAs},
	}
}

func serveHandshake(writer http.ResponseWriter, rpc testRPC, version string) {
	if rpc.Method == "initialize" {
		writer.Header().Set("Mcp-Session-Id", "test-session")
		respond(writer, rpc, fmt.Sprintf(`{"protocolVersion":%q,"capabilities":{"tools":{}},"serverInfo":{"name":"fake","version":"1"}}`, version))
		return
	}
	writer.WriteHeader(http.StatusAccepted)
}

func respond(writer http.ResponseWriter, rpc testRPC, result string) {
	writer.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(writer, `{"jsonrpc":"2.0","id":%s,"result":%s}`, rpc.ID, result)
}
