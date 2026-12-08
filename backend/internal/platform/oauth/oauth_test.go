package oauth

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestMCPDiscoveryAndTokenExchange(t *testing.T) {
	const resource = "https://tools.example/mcp"
	const issuer = "https://login.example/tenant"
	const tokenURL = issuer + "/token"
	const verifier = "test-pkce-verifier"
	client := &Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		response := func(status int, body string) *http.Response {
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
		}
		switch req.URL.String() {
		case resource:
			if req.Method != "POST" || req.Header.Get("Authorization") != "" {
				t.Fatal("expected unauthenticated initialize probe")
			}
			resp := response(401, "")
			resp.Header.Set("WWW-Authenticate", `Bearer resource_metadata="https://tools.example/metadata", scope="search"`)
			return resp, nil
		case "https://tools.example/metadata":
			return response(200, `{"resource":"https://tools.example/mcp","authorization_servers":["https://login.example/tenant"],"scopes_supported":["search","write"]}`), nil
		case "https://login.example/.well-known/oauth-authorization-server/tenant":
			return response(200, `{"issuer":"https://login.example/tenant","authorization_endpoint":"https://login.example/tenant/authorize","token_endpoint":"https://login.example/tenant/token","response_types_supported":["code"],"code_challenge_methods_supported":["S256"],"token_endpoint_auth_methods_supported":["client_secret_basic"]}`), nil
		case tokenURL:
			if err := req.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if id, secret, ok := req.BasicAuth(); !ok || id != "client" || secret != "demo-secret" || req.Form.Get("resource") != resource {
				t.Fatal("exchange is not bound to the registered client and its MCP resource")
			}
			switch req.Form.Get("grant_type") {
			case "authorization_code":
				if req.Form.Get("code_verifier") != verifier || req.Form.Get("redirect_uri") != "https://mindos.example/callback" {
					t.Fatal("authorization code exchange lost its verifier or callback")
				}
				return response(200, `{"access_token":"first","refresh_token":"old-refresh","token_type":"Bearer","expires_in":3600}`), nil
			case "refresh_token":
				if req.Form.Get("refresh_token") != "old-refresh" {
					t.Fatal("refresh did not use the stored refresh token")
				}
				return response(200, `{"access_token":"second","refresh_token":"rotated","token_type":"Bearer","expires_in":3600}`), nil
			}
		}
		t.Fatalf("unexpected request: %s %s", req.Method, req.URL)
		return nil, nil
	})}}
	provider, scopes, err := client.DiscoverMCP(t.Context(), resource, issuer)
	if err != nil {
		t.Fatal(err)
	}
	creds := Credentials{ClientID: "client", ClientSecret: "demo-secret", Resource: resource, RedirectURI: "https://mindos.example/callback", Scopes: scopes}
	authURL, err := AuthorizationURL(provider, creds, "bound-state", verifier)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("scope") != "search" || q.Get("state") != "bound-state" || q.Get("resource") != resource ||
		q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" ||
		strings.Contains(authURL, creds.ClientSecret) || strings.Contains(authURL, verifier) {
		t.Fatal("authorization URL is missing its binding or leaks a credential")
	}
	tokens, err := client.Exchange(t.Context(), provider, creds, "code", verifier)
	if err != nil || tokens.AccessToken != "first" || tokens.Expiry.IsZero() {
		t.Fatalf("exchange failed: %v", err)
	}
	tokens, err = client.Refresh(t.Context(), provider, creds, tokens.RefreshToken)
	if err != nil || tokens.AccessToken != "second" || tokens.RefreshToken != "rotated" {
		t.Fatalf("refresh failed: %v", err)
	}
}

func TestTokenErrorDoesNotExposeProviderText(t *testing.T) {
	client := &Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body, _ := json.Marshal(map[string]string{"error": "invalid_grant", "error_description": "do not disclose"})
		return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
	})}}
	p := Provider{TokenEndpoint: "https://id.example/token"}
	_, err := client.Refresh(t.Context(), p, Credentials{ClientID: "test"}, "secret")
	if !errors.Is(err, ErrInvalidGrant) || strings.Contains(err.Error(), "disclose") {
		t.Fatalf("expected a sanitized invalid_grant, got %v", err)
	}
}

func TestGitHubTokenExchangeUsesFormWhenMetadataOmitsAuthenticationMethods(t *testing.T) {
	provider := Provider{
		Issuer:                "https://github.com/login/oauth",
		AuthorizationEndpoint: "https://github.com/login/oauth/authorize",
		TokenEndpoint:         "https://github.com/login/oauth/access_token",
	}
	creds := Credentials{ClientID: "demo-client", ClientSecret: "demo-secret",
		RedirectURI: "http://localhost:5173/api/v1/mcp/oauth/callback", Resource: "https://api.githubcopilot.com/mcp/"}
	client := &Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if err := req.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if req.URL.String() != provider.TokenEndpoint || req.Header.Get("Authorization") != "" ||
			req.PostForm.Get("client_id") != "demo-client" || req.PostForm.Get("client_secret") != "demo-secret" ||
			req.PostForm.Get("resource") != creds.Resource {
			t.Fatal("GitHub token request must send client authentication in the form and preserve the MCP resource")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"token_type":"bearer","access_token":"demo-access"}`))}, nil
	})}}
	if _, err := client.Exchange(t.Context(), provider, creds, "demo-code", "demo-verifier"); err != nil {
		t.Fatalf("GitHub token exchange: %v", err)
	}
	if _, err := client.Refresh(t.Context(), provider, creds, "demo-refresh"); err != nil {
		t.Fatalf("GitHub token refresh: %v", err)
	}
}

func TestAuthorizationURLRejectsPreselectedProtocolParameters(t *testing.T) {
	provider := Provider{AuthorizationEndpoint: "https://id.example/authorize?redirect_uri=https://other.example/callback"}
	url, err := AuthorizationURL(provider, Credentials{ClientID: "client", RedirectURI: "https://mindos.example/callback"}, "state", "verifier")
	if !errors.Is(err, ErrDiscovery) || url != "" {
		t.Fatal("provider metadata overrode the registered callback")
	}
}

func TestMCPDiscoveryWithPublicInitialization(t *testing.T) {
	const endpoint = "https://tools.example/mcp"
	client := &Client{HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.String() {
		case endpoint:
			body = `{"jsonrpc":"2.0","id":1,"result":{}}`
		case "https://tools.example/.well-known/oauth-protected-resource/mcp":
			body = `{"resource":"https://tools.example/mcp","authorization_servers":["https://id.example"]}`
		case "https://id.example/.well-known/oauth-authorization-server":
			body = `{"issuer":"https://id.example","authorization_endpoint":"https://id.example/auth","token_endpoint":"https://id.example/token","response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`
		default:
			t.Fatalf("unexpected discovery URL: %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	provider, _, err := client.DiscoverMCP(t.Context(), endpoint, "")
	if err != nil || provider.Issuer != "https://id.example" {
		t.Fatalf("well-known discovery after public initialization failed: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
