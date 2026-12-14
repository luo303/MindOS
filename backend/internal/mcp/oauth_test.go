package mcp

import (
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
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/middleware"
	"github.com/luo303/mindos/backend/internal/migrate"
	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
	"github.com/luo303/mindos/backend/internal/platform/oauth"
	"github.com/luo303/mindos/backend/migrations"
)

func TestOAuthStartReportsDiscoveryTimeout(t *testing.T) {
	svc, db, owner, _ := setupMCP(t)
	client := &oauth.Client{HTTP: &http.Client{Transport: oauthResponse(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}}
	svc.WithOAuth(client, oauth.NewStore(db, svc.cipher), "https://mindos.example", auth.ValidateAuthorizationSessionTx)
	connection, err := svc.Create(t.Context(), owner, CreateInput{
		Name: "OAuth", Endpoint: "https://fixture.example/mcp", AuthMode: "oauth", OAuthClientID: "fixture-client",
	})
	if err != nil {
		t.Fatal(err)
	}
	const start = "/connections/:id/oauth/start"
	router := gin.New()
	router.POST(start, func(c *gin.Context) {
		auth.SetPrincipal(c, auth.Principal{UserID: owner, SessionID: 1})
	}, NewHandler(svc).OAuthStart)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("/connections/%d/oauth/start", connection.ID), nil))
	if res.Code != http.StatusBadGateway || !strings.Contains(res.Body.String(), `"code":"MCP_OAUTH_DISCOVERY"`) ||
		!strings.Contains(res.Body.String(), "超时") || !strings.Contains(res.Body.String(), "DNS") {
		t.Fatalf("discovery timeout response = %d %s", res.Code, res.Body.String())
	}
}

func TestOAuthConnectionLifecycle(t *testing.T) {
	svc, db, owner, other := setupMCP(t)
	ctx := t.Context()
	var refreshes atomic.Int32
	var invalidGrant atomic.Bool
	var expiryUnknown atomic.Bool
	var revokeSession atomic.Bool
	var rejectExchange atomic.Bool
	now := time.Now()
	session := auth.Session{UserID: owner, TokenHash: make([]byte, 32), LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := db.Create(&session).Error; err != nil {
		t.Fatal(err)
	}
	const endpoint = "https://fixture.example/mcp"
	const issuer = "https://login.example"
	client := &oauth.Client{HTTP: &http.Client{Transport: oauthResponse(func(req *http.Request) (*http.Response, error) {
		response := func(status int, body string) *http.Response {
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
		}
		switch req.URL.String() {
		case endpoint:
			r := response(401, "")
			r.Header.Set("WWW-Authenticate", `Bearer resource_metadata="https://fixture.example/metadata"`)
			return r, nil
		case "https://fixture.example/metadata":
			return response(200, `{"resource":"https://fixture.example/mcp","authorization_servers":["https://login.example"]}`), nil
		case "https://login.example/.well-known/oauth-authorization-server":
			return response(200, `{"issuer":"https://login.example","authorization_endpoint":"https://login.example/authorize","token_endpoint":"https://login.example/token","response_types_supported":["code"],"authorization_response_iss_parameter_supported":true,"code_challenge_methods_supported":["S256"],"token_endpoint_auth_methods_supported":["none"]}`), nil
		case "https://login.example/token":
			if err := req.ParseForm(); err != nil || req.Form.Get("resource") != endpoint {
				t.Error("token exchange lost the MCP resource")
			}
			if req.Form.Get("grant_type") == "refresh_token" {
				if req.Form.Get("refresh_token") != "initial-refresh" {
					t.Error("refresh lost the token from exchange")
				}
				refreshes.Add(1)
				if invalidGrant.Load() {
					return response(400, `{"error":"invalid_grant"}`), nil
				}
				return response(200, `{"token_type":"Bearer","access_token":"current-access","refresh_token":"rotated-refresh","expires_in":3600}`), nil
			}
			if rejectExchange.Load() {
				return response(400, `{"error":"invalid_client","error_description":"fixture-only-provider-detail"}`), nil
			}
			if revokeSession.Load() {
				if err := db.Delete(&session).Error; err != nil {
					t.Error("failed to revoke fake session")
				}
			}
			if expiryUnknown.Load() {
				return response(200, `{"token_type":"Bearer","access_token":"short-access","refresh_token":"initial-refresh"}`), nil
			}
			return response(200, `{"token_type":"Bearer","access_token":"short-access","refresh_token":"initial-refresh","expires_in":0}`), nil
		}
		t.Errorf("unexpected OAuth operation %s %s", req.Method, req.URL)
		return nil, ErrInvalid
	})}}
	svc.WithOAuth(client, oauth.NewStore(db, svc.cipher), "https://mindos.example", auth.ValidateAuthorizationSessionTx)
	created, err := svc.Create(ctx, owner, CreateInput{Name: "OAuth", Endpoint: endpoint, AuthMode: "oauth", OAuthClientID: "fixture-client"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Update(ctx, owner, created.ID, UpdateInput{Enabled: new(true)}); !errors.Is(err, ErrOAuthRequired) {
		t.Fatalf("enabling unconnected OAuth: %v", err)
	}
	address, err := svc.BeginOAuth(ctx, owner, session.ID, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	state := parsed.Query().Get("state")
	if _, err := svc.CompleteOAuth(ctx, other, session.ID, state, "code", issuer); !errors.Is(err, oauth.ErrState) {
		t.Fatalf("cross-account OAuth callback: %v", err)
	}
	if _, err := svc.CompleteOAuth(ctx, owner, session.ID+1, state, "code", issuer); !errors.Is(err, oauth.ErrState) {
		t.Fatalf("cross-session OAuth callback: %v", err)
	}
	if _, err := svc.CompleteOAuth(ctx, owner, session.ID, state, "code", issuer); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CompleteOAuth(ctx, owner, session.ID, state, "code", issuer); !errors.Is(err, oauth.ErrState) {
		t.Fatalf("duplicate OAuth callback: %v", err)
	}
	conn, err := findConnection(db, owner, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for range 2 {
		workers.Go(func() {
			token, err := svc.connectionToken(ctx, conn)
			if err != nil || token != "current-access" {
				t.Errorf("concurrent token refresh failed: %v", err)
			}
		})
	}
	workers.Wait()
	conn, err = findConnection(db, owner, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := svc.openGrant(conn)
	if err != nil || grant.RefreshToken != "rotated-refresh" || refreshes.Load() != 1 || conn.Version != created.Version+1 {
		t.Fatalf("expected one refresh to save rotated credentials and preserve binding version: version=%d refreshes=%d err=%v", conn.Version, refreshes.Load(), err)
	}

	svc.openSession = func(_ context.Context, address, token string) (remoteSession, error) {
		if token == "short-access" {
			return nil, platformmcp.ErrUnauthorized
		}
		if address != endpoint || token != "current-access" {
			t.Error("MCP did not use the refreshed token")
		}
		return catalogSession{list: func(context.Context) ([]*sdk.Tool, error) {
			return []*sdk.Tool{remoteTool("search", "search notes")}, nil
		}}, nil
	}
	view, err := svc.Refresh(ctx, owner, conn.ID)
	if err != nil || len(view.Tools) != 1 {
		t.Fatalf("refresh catalog: %v", err)
	}
	tool := view.Tools[0]
	if _, err := svc.SetPolicy(ctx, owner, conn.ID, tool.ID, tool.Version, PolicyApprovalRequired); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Update(ctx, owner, conn.ID, UpdateInput{Enabled: new(true)}); err != nil {
		t.Fatal(err)
	}
	bindings, err := svc.LoadEnabledTools(ctx, owner)
	if err != nil || len(bindings) != 1 {
		t.Fatalf("authorized tool bindings: %d, %v", len(bindings), err)
	}
	prepared, err := svc.Prepare(ctx, owner, bindings[0], json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("tool preflight did not use the OAuth connection: %v", err)
	}
	prepared.Close()
	if _, err := svc.DisconnectOAuth(ctx, owner, conn.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.ValidateBinding(ctx, owner, bindings[0]); !errors.Is(err, ErrConflict) {
		t.Fatalf("disconnect did not invalidate old approval binding: %v", err)
	}
	newState := func() string {
		t.Helper()
		address, err := svc.BeginOAuth(ctx, owner, session.ID, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		return parsed.Query().Get("state")
	}
	core, logs := observer.New(zap.InfoLevel)
	router := gin.New()
	router.Use(middleware.RequestID(), middleware.Logger(zap.New(core)))
	const callback = "/api/v1/mcp/oauth/callback"
	router.GET(callback, func(c *gin.Context) {
		auth.SetPrincipal(c, auth.Principal{UserID: owner, SessionID: session.ID})
	}, NewHandler(svc).OAuthCallback)
	rejectExchange.Store(true)
	for _, attempt := range []struct {
		state, issuer, stage string
	}{
		{"", issuer, "callback_parameters"},
		{"fixture-only-invalid-state", issuer, "state"},
		{newState(), "", "issuer"},
		{newState(), issuer, "token_exchange"},
	} {
		query := url.Values{"code": {"fixture-only-authorization-code"}}
		if attempt.state != "" {
			query.Set("state", attempt.state)
		}
		if attempt.issuer != "" {
			query.Set("iss", attempt.issuer)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, callback+"?"+query.Encode(), nil))
		if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/settings?mcp_oauth=failed" {
			t.Fatalf("callback %s redirect = %d %q", attempt.stage, res.Code, res.Header().Get("Location"))
		}
		entries := logs.TakeAll()
		if len(entries) != 1 {
			t.Fatalf("callback %s emitted %d logs", attempt.stage, len(entries))
		}
		fields := entries[0].ContextMap()
		messages, ok := fields["errors"].([]any)
		if !ok || len(messages) != 1 || messages[0] != "mcp oauth callback failed: "+attempt.stage ||
			fields["request_id"] != res.Header().Get(middleware.RequestIDHeader) || fields["query"] != nil {
			t.Fatalf("callback %s did not record only the safe failure stage with its request ID", attempt.stage)
		}
	}
	rejectExchange.Store(false)
	expiryUnknown.Store(true)
	if _, err := svc.CompleteOAuth(ctx, owner, session.ID, newState(), "code", issuer); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Refresh(ctx, owner, created.ID); err != nil || refreshes.Load() != 2 {
		t.Fatalf("read-only discovery did not refresh once after 401: %v", err)
	}
	expiryUnknown.Store(false)
	if _, err := svc.CompleteOAuth(ctx, owner, session.ID, newState(), "code", issuer); err != nil {
		t.Fatal(err)
	}
	invalidGrant.Store(true)
	conn, err = findConnection(db, owner, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.connectionToken(ctx, conn); !errors.Is(err, ErrOAuthRequired) {
		t.Fatalf("revoked refresh grant: %v", err)
	}
	conn, err = findConnection(db, owner, created.ID)
	if err != nil || conn.oauthStatus() != "needs_authorization" || conn.Enabled {
		t.Fatalf("revoked refresh grant remained usable: %v", err)
	}
	revokeSession.Store(true)
	if _, err := svc.CompleteOAuth(ctx, owner, session.ID, newState(), "code", issuer); !errors.Is(err, auth.ErrSessionInvalid) {
		t.Fatalf("saved authorization after its initiating session was revoked: %v", err)
	}
}

func TestOAuthMigrationRollbackPreservesBearer(t *testing.T) {
	svc, db, owner, _ := setupMCP(t)
	ctx := t.Context()
	legacy := createConnection(t, svc, owner)
	if _, err := svc.Update(ctx, owner, legacy.ID, UpdateInput{Enabled: new(true)}); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	runner := migrate.New(sqlDB, migrations.FS)
	if err := runner.Down(ctx); err != nil {
		t.Fatal(err)
	}
	if err := runner.Down(ctx); err != nil {
		t.Fatal(err)
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	c, err := findConnection(db, owner, legacy.ID)
	if err != nil || !c.Enabled || c.AuthMode != authBearer {
		t.Fatalf("legacy connection after rollback: %v", err)
	}
	if token, err := svc.bearerToken(c); err != nil || token != fakeBearer {
		t.Fatalf("legacy bearer was replaced: %v", err)
	}
}

type oauthResponse func(*http.Request) (*http.Response, error)

func (f oauthResponse) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
