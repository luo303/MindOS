package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"
	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/platform/oauth"
)

const providerFixtureSecret = "fixture-only-secret"
const providerFixtureClient = "fixture-client"

func setProviderCredentials(t *testing.T, svc *Service, db *gorm.DB, p Provider, id, secret string, updates map[string]any) {
	t.Helper()
	sealed, err := svc.cipher.Encrypt(secret, ProviderAAD(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	updates["enabled"], updates["client_id"], updates["client_secret_cipher"] = true, id, sealed
	if err := db.Model(&Provider{}).Where("id = ?", p.ID).Updates(updates).Error; err != nil {
		t.Fatal(err)
	}
}

func testProviderOAuth(t *testing.T, svc *Service, db *gorm.DB, owner int64, transport oauthResponse) auth.Session {
	t.Helper()
	now := time.Now()
	session := auth.Session{UserID: owner, TokenHash: make([]byte, 32), LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := db.Create(&session).Error; err != nil {
		t.Fatal(err)
	}
	svc.WithOAuth(&oauth.Client{HTTP: &http.Client{Transport: transport}}, oauth.NewStore(db, svc.cipher),
		"https://mindos.example", auth.ValidateAuthorizationSessionTx)
	return session
}

func providerAuthorization(t *testing.T, address string) (*url.URL, url.Values) {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Query().Get("state") == "" {
		t.Fatal("expected a public HTTPS authorization URL and state")
	}
	return u, u.Query()
}

func TestBuiltinProviderOAuthLifecycle(t *testing.T) {
	svc, db, owner, other := setupMCP(t)
	p := providerBySlug(t, svc, "github")
	setProviderCredentials(t, svc, db, p, providerFixtureClient, providerFixtureSecret, map[string]any{})
	const rotatedClient, rotatedSecret = "rotated-fixture-client", "rotated-fixture-secret"
	const callbackURI = "https://mindos.example/api/v1/mcp/oauth/callback"
	var exchanges, refreshes int
	var challenge string
	wantClient, wantSecret := providerFixtureClient, providerFixtureSecret
	rejectExchange := false
	session := testProviderOAuth(t, svc, db, owner, func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || req.URL.String() != p.TokenEndpoint {
			t.Errorf("pinned OAuth made an unexpected outbound request: %s %s", req.Method, req.URL.Path)
			return nil, oauth.ErrExchange
		}
		if err := req.ParseForm(); err != nil || req.Form.Get("client_id") != wantClient ||
			req.Form.Get("client_secret") != wantSecret || req.Form.Get("resource") != p.Endpoint {
			t.Error("token request did not use the pinned client and resource")
		}
		status, body := http.StatusOK, `{"token_type":"Bearer","access_token":"fixture-access","refresh_token":"fixture-refresh","expires_in":0}`
		if req.Form.Get("grant_type") == "refresh_token" {
			refreshes++
			if req.Form.Get("refresh_token") != "fixture-refresh" {
				t.Error("missing saved refresh token")
			}
			body = `{"token_type":"Bearer","access_token":"fixture-refreshed","expires_in":3600}`
		} else {
			exchanges++
			if req.Form.Get("redirect_uri") != callbackURI || oauth2.S256ChallengeFromVerifier(req.Form.Get("code_verifier")) != challenge {
				t.Error("exchange did not use the redirect URI and PKCE verifier of the issued flow")
			}
			if rejectExchange {
				status, body = http.StatusBadRequest, `{"error":"invalid_grant"}`
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	ctx := t.Context()
	router := gin.New()
	router.Use(func(c *gin.Context) { auth.SetPrincipal(c, auth.Principal{UserID: owner, SessionID: session.ID}) })
	router.POST("/providers/:provider/connect", NewHandler(svc).ConnectProvider)
	router.GET("/callback", NewHandler(svc).OAuthCallback)
	request := func(path string, body io.Reader) *httptest.ResponseRecorder {
		method := http.MethodPost
		if strings.HasPrefix(path, "/callback") {
			method = http.MethodGet
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequestWithContext(ctx, method, path, body))
		return res
	}
	bad := request("/providers/github/connect", strings.NewReader(`{"endpoint":"https://custom.example/mcp"}`))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("endpoint override status = %d, want 400", bad.Code)
	}
	res := request("/providers/github/connect", nil)
	if res.Code != http.StatusOK || res.Header().Get("Cache-Control") != "no-store" || strings.Contains(res.Body.String(), providerFixtureSecret) {
		t.Fatalf("connect response status = %d, expected a non-cacheable credential-free response", res.Code)
	}
	var envelope struct{ Data providerConnectResult }
	if err := json.Unmarshal(res.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	c := envelope.Data.Connection
	if c.ID <= 0 || c.Enabled || c.OAuthStatus != "needs_authorization" || c.Provider == nil || *c.Provider != p.ID {
		t.Fatal("connect did not return the pending provider connection")
	}
	before, err := findConnection(db, owner, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := svc.openOAuth(before, "secret", before.OAuthSecretCipher)
	if err != nil || secret != providerFixtureSecret {
		t.Fatal("connection secret did not round-trip under its AAD")
	}
	if _, err := svc.cipher.Decrypt(before.OAuthSecretCipher, ProviderAAD(p.ID)); err == nil {
		t.Fatal("connection ciphertext can be opened with provider AAD")
	}
	if _, err := svc.BeginOAuth(ctx, other, session.ID, c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-account OAuth start: %v", err)
	}
	u, query := providerAuthorization(t, envelope.Data.AuthorizationURL)
	if u.Host != "github.com" || u.Path != "/login/oauth/authorize" || query.Get("scope") != "repo read:org" ||
		query.Get("redirect_uri") != callbackURI || query.Get("code_challenge_method") != "S256" {
		t.Fatal("authorization URL did not use pinned GitHub parameters")
	}
	challenge = query.Get("code_challenge")
	for i, input := range []UpdateInput{
		{Endpoint: new("https://custom.example/mcp")}, {AuthMode: new(authBearer)}, {BearerToken: new("")},
		{OAuthClientID: new("other-client")}, {OAuthClientSecret: new("")}, {OAuthIssuer: new("https://login.example")},
	} {
		if _, err := svc.Update(ctx, owner, c.ID, input); !errors.Is(err, ErrInvalid) {
			t.Fatalf("editing pinned configuration %d: %v", i, err)
		}
	}
	if _, err := svc.Update(ctx, owner, c.ID, UpdateInput{Enabled: new(true)}); !errors.Is(err, ErrOAuthRequired) {
		t.Fatalf("enabling an unapproved connection: %v", err)
	}
	complete := func(values url.Values, issuer string) *httptest.ResponseRecorder {
		query := url.Values{"state": {values.Get("state")}, "code": {"fixture-code"}}
		if issuer != "" {
			query.Set("iss", issuer)
		}
		return request("/callback?"+query.Encode(), nil)
	}
	res = complete(query, "") // GitHub may omit iss; require_issuer=false allows it.
	location := fmt.Sprintf("/settings/mcp?mcp_oauth=authorized&mcp_connection_id=%d", c.ID)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != location || res.Header().Get("Referrer-Policy") != "no-referrer" || exchanges != 1 {
		t.Fatal("callback did not identify only the successfully authorized connection")
	}
	if res := complete(query, ""); strings.Contains(res.Header().Get("Location"), "authorized") || exchanges != 1 {
		t.Fatal("callback state replay was accepted")
	}
	failCatalog := true
	svc.openSession = func(_ context.Context, endpoint, token string) (remoteSession, error) {
		if failCatalog {
			return nil, errors.New("fixture catalog unavailable")
		}
		if endpoint != p.Endpoint || token != "fixture-refreshed" {
			return nil, errors.New("unexpected endpoint or refreshed grant")
		}
		return catalogSession{list: func(context.Context) ([]*sdk.Tool, error) {
			return []*sdk.Tool{remoteTool("fixture_read", "Fixture read tool")}, nil
		}}, nil
	}
	if _, err := svc.Refresh(ctx, owner, c.ID); err == nil {
		t.Fatal("failed catalog refresh was accepted")
	}
	if items, err := svc.List(ctx, owner); err != nil || len(items) != 1 || items[0].Enabled || items[0].OAuthStatus != "authorized" {
		t.Fatal("failed refresh must leave the connection authorized but disabled")
	}
	failCatalog = false
	if view, err := svc.Refresh(ctx, owner, c.ID); err != nil || len(view.Tools) != 1 || view.Enabled || refreshes != 1 {
		t.Fatalf("refresh must use the saved pinned grant without enabling: %v", err)
	}
	if view, err := svc.Update(ctx, owner, c.ID, UpdateInput{Name: new("My GitHub"), Enabled: new(true)}); err != nil || !view.Enabled {
		t.Fatalf("enabling a refreshed connection: %v", err)
	}
	before, err = findConnection(db, owner, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	setProviderCredentials(t, svc, db, p, rotatedClient, rotatedSecret, map[string]any{"issuer": "https://github.com", "require_issuer": true})
	wantClient, wantSecret = rotatedClient, rotatedSecret
	start := func() url.Values {
		t.Helper()
		authorizationURL, err := svc.BeginOAuth(ctx, owner, session.ID, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, params := providerAuthorization(t, authorizationURL)
		if params.Get("client_id") != rotatedClient {
			t.Fatal("reauthorization did not read the current catalog credentials")
		}
		challenge = params.Get("code_challenge")
		return params
	}
	for _, issuer := range []string{"", "https://elsewhere.example"} {
		if res := complete(start(), issuer); strings.Contains(res.Header().Get("Location"), "authorized") || exchanges != 1 {
			t.Fatal("required or mismatched issuer was accepted")
		}
	}
	rejectExchange = true
	if res := complete(start(), "https://github.com"); strings.Contains(res.Header().Get("Location"), "authorized") || exchanges != 2 {
		t.Fatal("failed exchange was reported as authorized")
	}
	after, err := findConnection(db, owner, c.ID)
	if err != nil || !after.Enabled || after.Version != before.Version || after.OAuthClientID != providerFixtureClient ||
		!bytes.Equal(after.OAuthGrantCipher, before.OAuthGrantCipher) || !bytes.Equal(after.OAuthSecretCipher, before.OAuthSecretCipher) {
		t.Fatal("failed reauthorization changed the working connection")
	}
	stale := start()
	if err := db.Model(&Provider{}).Where("id = ?", p.ID).UpdateColumn("require_issuer", false).Error; err != nil {
		t.Fatal(err)
	}
	if res := complete(stale, "https://github.com"); strings.Contains(res.Header().Get("Location"), "authorized") || exchanges != 2 {
		t.Fatal("callback used stale provider configuration")
	}
	rejectExchange = false
	if res := complete(start(), "https://github.com"); res.Header().Get("Location") != location || exchanges != 3 {
		t.Fatal("valid reauthorization failed")
	}
	after, err = findConnection(db, owner, c.ID)
	if err != nil || after.Enabled || after.OAuthClientID != rotatedClient || after.Name != "My GitHub" {
		t.Fatal("successful reauthorization did not update the connection snapshot")
	}
	if secret, err := svc.openOAuth(after, "secret", after.OAuthSecretCipher); err != nil || secret != rotatedSecret {
		t.Fatal("rotated credential did not round-trip")
	}
}

// GitHub's authorization response carries RFC 9207 iss even though its OAuth
// App documentation lists only code and state. The seeded issuer must match it;
// a missing iss stays allowed because require_issuer is false.
func TestBuiltinProviderGitHubIssuerCallback(t *testing.T) {
	svc, db, owner, _ := setupMCP(t)
	p := providerBySlug(t, svc, "github")
	if p.Issuer != "https://github.com/login/oauth" {
		t.Fatalf("seeded GitHub issuer = %q", p.Issuer)
	}
	setProviderCredentials(t, svc, db, p, providerFixtureClient, providerFixtureSecret, map[string]any{})
	session := testProviderOAuth(t, svc, db, owner, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
			`{"token_type":"bearer","access_token":"fixture-access"}`))}, nil
	})
	connect, err := svc.ConnectProvider(t.Context(), owner, session.ID, p.Slug)
	if err != nil {
		t.Fatal(err)
	}
	start := func() url.Values {
		t.Helper()
		address, err := svc.BeginOAuth(t.Context(), owner, session.ID, connect.Connection.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, query := providerAuthorization(t, address)
		return query
	}
	complete := func(query url.Values, issuer string) (int64, error) {
		return svc.CompleteOAuth(t.Context(), owner, session.ID, query.Get("state"), "fixture-code", issuer)
	}
	if id, err := complete(start(), "https://github.com/login/oauth"); err != nil || id != connect.Connection.ID {
		t.Fatalf("GitHub issuer callback: id = %d, err = %v", id, err)
	}
	if _, err := complete(start(), "https://github.com"); !errors.Is(err, errOAuthCallbackIssuer) {
		t.Fatalf("mismatched issuer error = %v", err)
	}
	if id, err := complete(start(), ""); err != nil || id != connect.Connection.ID {
		t.Fatalf("missing issuer with require_issuer=false: id = %d, err = %v", id, err)
	}
	after, err := findConnection(db, owner, connect.Connection.ID)
	if err != nil || after.OAuthIssuer != p.Issuer || len(after.OAuthGrantCipher) == 0 {
		t.Fatalf("callback did not persist the pinned issuer and grant: %+v, err = %v", after, err)
	}
}

func TestBuiltinProviderConnectConcurrency(t *testing.T) {
	svc, db, owner, other := setupMCP(t)
	p := providerBySlug(t, svc, "asana")
	session := testProviderOAuth(t, svc, db, owner, func(*http.Request) (*http.Response, error) {
		t.Error("connect must not make an outbound request")
		return nil, oauth.ErrExchange
	})
	if _, err := svc.ConnectProvider(t.Context(), owner, session.ID, p.Slug); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("unconfigured provider: %v", err)
	}
	setProviderCredentials(t, svc, db, p, providerFixtureClient, providerFixtureSecret, map[string]any{"token_endpoint": "http://oauth.example/token"})
	if _, err := svc.ConnectProvider(t.Context(), owner, session.ID, p.Slug); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("insecure catalog endpoint: %v", err)
	}
	if items, err := svc.List(t.Context(), owner); err != nil || len(items) != 0 {
		t.Fatal("unavailable provider must not create a connection")
	}
	setProviderCredentials(t, svc, db, p, providerFixtureClient, providerFixtureSecret, map[string]any{"token_endpoint": p.TokenEndpoint})
	var wg sync.WaitGroup
	start := make(chan struct{})
	ids := make(chan int64, 8)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for range cap(ids) {
		wg.Go(func() {
			<-start
			result, err := svc.ConnectProvider(ctx, owner, session.ID, p.Slug)
			if err != nil {
				t.Errorf("concurrent connect: %v", err)
				return
			}
			if u, err := url.Parse(result.AuthorizationURL); err != nil || u.Query().Has("scope") {
				t.Error("empty scopes must omit the scope parameter")
			}
			ids <- result.Connection.ID
		})
	}
	close(start)
	wg.Wait()
	close(ids)
	var first int64
	for id := range ids {
		if first == 0 {
			first = id
		} else if first != id {
			t.Fatal("concurrent connects returned different connections")
		}
	}
	if first == 0 {
		t.Fatal("no connection was created")
	}
	if result, err := svc.ConnectProvider(ctx, other, session.ID, p.Slug); err != nil || result.Connection.ID == first {
		t.Fatalf("different account must get its own connection: %v", err)
	}
	if err := db.Model(&Provider{}).Where("id = ?", p.ID).UpdateColumn("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConnectProvider(ctx, owner, session.ID, p.Slug); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("disabled provider: %v", err)
	}
	if items, err := svc.List(ctx, owner); err != nil || len(items) != 1 || items[0].ID != first {
		t.Fatalf("owner catalog did not preserve exactly one connection: %v", err)
	}
}
