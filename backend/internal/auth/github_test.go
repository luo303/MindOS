package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/luo303/mindos/backend/internal/middleware"
	"github.com/luo303/mindos/backend/internal/platform/oauth"
)

const githubFixtureOrigin = "https://mindos.example"

type githubTransport func(*http.Request) (*http.Response, error)

func (f githubTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestGitHubRequiresClientSecret(t *testing.T) {
	provider := newGitHubFixture(t)
	cfg := githubFixtureConfig()
	cfg.ClientSecret = ""
	h := NewHandler(nil, true).WithGitHub(provider.client, &oauth.Store{}, cfg)
	router := githubFixtureRouter(h)
	status := httptest.NewRecorder()
	router.ServeHTTP(status, httptest.NewRequest(http.MethodGet, "/auth/github", nil))
	if status.Code != http.StatusOK || !strings.Contains(status.Body.String(), `"enabled":false`) {
		t.Fatalf("status = %d, body = %s", status.Code, status.Body.String())
	}
	start := httptest.NewRecorder()
	router.ServeHTTP(start, httptest.NewRequest(http.MethodPost, "/auth/github/start", nil))
	if start.Code != http.StatusServiceUnavailable || !strings.Contains(start.Body.String(), "GITHUB_DISABLED") {
		t.Fatalf("disabled start = %d, body = %s", start.Code, start.Body.String())
	}
}

func TestGitHubFixedAuthorizationAndBrowserState(t *testing.T) {
	provider := newGitHubFixture(t)
	core, logs := observer.New(zap.WarnLevel)
	h := NewHandler(NewService(nil, 0, true, zap.New(core)), true).WithGitHub(provider.client, &oauth.Store{}, githubFixtureConfig())
	h.github.store = &githubMemoryStore{state: make(map[string]githubMemoryState)}
	router := githubFixtureRouter(h)
	start, cookies := startGitHubFixture(t, router)
	provider.setAuthorization(t, start, "user:email")
	browser := findGitHubTestCookie(t, cookies, githubBrowserCookie)
	if !browser.Secure || !browser.HttpOnly || browser.SameSite != http.SameSiteLaxMode ||
		browser.MaxAge <= 0 || browser.Path != "/" || browser.Domain != "" {
		t.Fatal("browser binding cookie is missing its security attributes")
	}
	provider.profile = `{"id":0,"login":"fixture","email":"person@example.com"}`
	state := start.Get("state")
	_, key, _ := strings.Cut(state, ".")
	for _, attempt := range []struct {
		state, location, stage string
		cookie                 *http.Cookie
		exchanges              int
	}{
		{state, "/login?github=failed", "browser_cookie", nil, 0},
		{state, "/login?github=failed", "state", &http.Cookie{Name: browser.Name, Value: "other-browser"}, 0},
		{"github_link." + key, "/login?github=failed", "callback_parameters", browser, 0},
		{state, "/login?github=failed", "github_user", browser, 1},
		{state, "/login?github=failed", "state", browser, 1},
	} {
		resp := finishGitHubFixture(router, attempt.state, attempt.cookie)
		if resp.Code != http.StatusSeeOther || resp.Header().Get("Location") != attempt.location ||
			resp.Header().Get("Cache-Control") != "no-store" || resp.Header().Get("Referrer-Policy") != "no-referrer" ||
			provider.exchanges != attempt.exchanges {
			t.Fatalf("callback status = %d, location = %q, exchanges = %d", resp.Code, resp.Header().Get("Location"), provider.exchanges)
		}
		for _, cookie := range resp.Result().Cookies() {
			if cookie.Name == CookieName {
				t.Fatal("callback created an unexpected session")
			}
		}
		entries := logs.TakeAll()
		if len(entries) != 1 || entries[0].Message != "github oauth callback failed" {
			t.Fatalf("expected one callback failure log for %q, got %d entries", attempt.stage, len(entries))
		}
		fields := entries[0].ContextMap()
		if requestID := resp.Header().Get(middleware.RequestIDHeader); requestID == "" ||
			len(fields) != 2 || fields["request_id"] != requestID || fields["stage"] != attempt.stage {
			t.Fatalf("expected callback failure stage %q and its request ID", attempt.stage)
		}
	}
	if provider.emailRequests != 0 || provider.profileRequests != 1 {
		t.Fatalf("invalid numeric identity reached provisioning")
	}

	start, cookies = startGitHubFixture(t, router)
	browser = findGitHubTestCookie(t, cookies, githubBrowserCookie)
	denied := url.Values{"state": {start.Get("state")}, "error": {"access_denied"}}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/callback?"+denied.Encode(), nil)
	req.AddCookie(browser)
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/login?github=failed" || provider.exchanges != 1 {
		t.Fatalf("denied callback status = %d, location = %q, exchanges = %d", res.Code, res.Header().Get("Location"), provider.exchanges)
	}
	for _, cookie := range res.Result().Cookies() {
		if cookie.Name == CookieName {
			t.Fatal("denied callback created a session")
		}
	}
}

func TestGitHubStartRequiresConfiguredBrowserOrigin(t *testing.T) {
	provider := newGitHubFixture(t)
	cfg := githubFixtureConfig()
	cfg.Origin = "http://localhost:5173"
	h := NewHandler(NewService(nil, 0, true, nil), false).WithGitHub(provider.client, &oauth.Store{}, cfg)
	store := &githubMemoryStore{state: make(map[string]githubMemoryState)}
	h.github.store = store
	router := githubFixtureRouter(h)

	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5173/auth/github/start", nil)
	req.Header.Set("Origin", "http://127.0.0.1:5173")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), cfg.Origin) ||
		len(store.state) != 0 || len(res.Result().Cookies()) != 0 {
		t.Fatalf("wrong browser origin status = %d, saved states = %d, cookies = %d", res.Code, len(store.state), len(res.Result().Cookies()))
	}

	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080/auth/github/start", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	res = httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK || len(store.state) != 1 || len(res.Result().Cookies()) != 1 {
		t.Fatalf("configured browser origin status = %d, saved states = %d, cookies = %d", res.Code, len(store.state), len(res.Result().Cookies()))
	}
}

func TestGitHubProfileRequiresPositiveNumericID(t *testing.T) {
	provider := newGitHubFixture(t)
	h := NewHandler(nil, true).WithGitHub(provider.client, &oauth.Store{}, githubFixtureConfig())
	for _, tc := range []struct {
		raw  string
		want int64
	}{
		{`{"id":9007199254740993,"login":"renameable","email":"untrusted@example.com"}`, 9007199254740993},
		{`{"id":"123"}`, 0},
		{`{"id":-3}`, 0},
		{`{"id":1.5}`, 0},
		{`{"id":9223372036854775808}`, 0},
		{`{"login":"no-numeric-id"}`, 0},
	} {
		provider.profile = tc.raw
		got, err := h.github.userID(t.Context(), "fixture-access")
		if (err != nil) != (tc.want == 0) || got != tc.want {
			t.Fatalf("numeric ID = %d, err = %v, want %d", got, err, tc.want)
		}
	}
}

func TestGitHubRequiresVerifiedPrimaryEmail(t *testing.T) {
	provider := newGitHubFixture(t)
	h := NewHandler(nil, true).WithGitHub(provider.client, &oauth.Store{}, githubFixtureConfig())
	for _, tc := range []struct{ body, want string }{
		{`[{"email":"alternate@example.com","verified":true},{"email":" Person@example.COM ","primary":true,"verified":true}]`, "person@example.com"},
		{`[{"email":"alternate@example.com","verified":true},{"email":"primary@example.com","primary":true,"verified":false}]`, ""},
		{`[{"email":"invalid-email","primary":true,"verified":true}]`, ""},
		{`[{"email":"a@example.com","primary":true,"verified":true},{"email":"b@example.com","primary":true,"verified":true}]`, ""},
		{`null`, ""},
	} {
		provider.emails = tc.body
		email, err := h.github.primaryEmail(t.Context(), "fixture-access")
		if email != tc.want || (err != nil) != (tc.want == "") {
			t.Fatalf("primary email = %q, err = %v, want %q", email, err, tc.want)
		}
	}
}

func TestGitHubProfileRejectsRedirectAndOversizedBody(t *testing.T) {
	provider := newGitHubFixture(t)
	h := NewHandler(nil, true).WithGitHub(provider.client, &oauth.Store{}, githubFixtureConfig())
	provider.redirectProfile = true
	if _, err := h.github.userID(t.Context(), "fixture-access"); err == nil || provider.profileRequests != 1 {
		t.Fatal("accepted a redirect from the profile endpoint")
	}
	provider.redirectProfile = false
	provider.profile = `{"id":123}` + strings.Repeat(" ", 1<<20)
	if _, err := h.github.userID(t.Context(), "fixture-access"); err == nil {
		t.Fatal("accepted an oversized profile")
	}
}

type githubMemoryState struct {
	purpose, binding string
	data             []byte
}
type githubMemoryStore struct{ state map[string]githubMemoryState }

func (s *githubMemoryStore) Save(_ context.Context, purpose, binding string, data any) (string, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	key := rand.Text()
	s.state[key] = githubMemoryState{purpose, binding, raw}
	return key, nil
}

func (s *githubMemoryStore) Take(_ context.Context, purpose, binding, key string, dst any) error {
	stored, ok := s.state[key]
	if !ok || stored.purpose != purpose || stored.binding != binding {
		return oauth.ErrState
	}
	delete(s.state, key)
	return json.Unmarshal(stored.data, dst)
}

type githubFixture struct {
	client                                    *oauth.Client
	challenge, profile, emails                string
	exchanges, profileRequests, emailRequests int
	redirectProfile                           bool
}

func githubFixtureConfig() GitHubConfig {
	return GitHubConfig{ClientID: "fixture-client", ClientSecret: "fixture-secret", Origin: githubFixtureOrigin}
}

func newGitHubFixture(t *testing.T) *githubFixture {
	t.Helper()
	f := &githubFixture{profile: `{"id":42}`, emails: `[{"primary":true,"verified":true,"email":"person@example.com"}]`}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"https://github.com/", "https://api.github.com/"} {
		target, _ := url.Parse(address)
		jar.SetCookies(target, []*http.Cookie{{Name: "fixture", Value: "must-not-be-forwarded", Secure: true}})
	}
	f.client = &oauth.Client{HTTP: &http.Client{Jar: jar, Transport: githubTransport(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Cookie") != "" {
			t.Error("GitHub request forwarded a cookie")
		}
		status, headers, body := http.StatusOK, make(http.Header), ""
		switch req.URL.Scheme + "://" + req.URL.Host + req.URL.Path {
		case "https://github.com/login/oauth/access_token":
			f.exchanges++
			if req.Method != http.MethodPost || req.ParseForm() != nil || req.PostForm.Get("client_secret") != "fixture-secret" ||
				req.PostForm.Get("client_id") != "fixture-client" || req.PostForm.Get("code") != "fixture-code" ||
				req.PostForm.Get("redirect_uri") != githubFixtureOrigin+"/api/v1/auth/github/callback" ||
				req.Header.Get("Authorization") != "" || req.PostForm.Has("resource") {
				t.Error("GitHub token request did not use the expected fixed registration")
			}
			hash := sha256.Sum256([]byte(req.PostForm.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(hash[:]) != f.challenge {
				t.Error("GitHub token request did not prove the PKCE challenge")
			}
			body = `{"access_token":"fixture-access","token_type":"bearer"}`
		case "https://api.github.com/user":
			f.profileRequests++
			if f.redirectProfile {
				status = http.StatusFound
				headers.Set("Location", "https://untrusted.example/profile")
			}
			body = f.profile
		case "https://api.github.com/user/emails":
			f.emailRequests++
			body = f.emails
		default:
			t.Error("unexpected GitHub request")
			return nil, errors.New("unexpected GitHub request")
		}
		if req.URL.Host == "api.github.com" && (req.Method != http.MethodGet || req.Header.Get("Authorization") != "Bearer fixture-access") {
			t.Error("GitHub API request is missing the access token")
		}
		headers.Set("Content-Type", "application/json")
		return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	return f
}

func githubFixtureRouter(h *Handler) *gin.Engine {
	r := gin.New()
	r.Use(middleware.RequestID())
	r.GET("/auth/github", h.GitHubStatus)
	r.POST("/auth/github/start", h.GitHubStart)
	r.GET("/api/v1/auth/github/callback", h.GitHubCallback)
	return r
}

func (f *githubFixture) setAuthorization(t *testing.T, params url.Values, scope string) {
	t.Helper()
	if params.Get("redirect_uri") != githubFixtureOrigin+"/api/v1/auth/github/callback" ||
		params.Get("client_id") != "fixture-client" || params.Get("scope") != scope ||
		params.Get("code_challenge_method") != "S256" || params.Get("code_challenge") == "" ||
		params.Has("client_secret") || params.Has("resource") {
		t.Fatal("GitHub authorization URL parameters are invalid")
	}
	f.challenge = params.Get("code_challenge")
}

func startGitHubFixture(t *testing.T, router http.Handler) (url.Values, []*http.Cookie) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/auth/github/start", nil)
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	var payload struct {
		Data struct {
			Authorization string `json:"authorization_url"`
		}
	}
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &payload) != nil {
		t.Fatalf("GitHub authorization start = %d", res.Code)
	}
	target, err := url.Parse(payload.Data.Authorization)
	if err != nil || target.Scheme != "https" || target.Host != "github.com" || target.Path != "/login/oauth/authorize" {
		t.Fatal("unexpected authorization host or path")
	}
	return target.Query(), res.Result().Cookies()
}

func finishGitHubFixture(router http.Handler, state string, cookie *http.Cookie) *httptest.ResponseRecorder {
	params := url.Values{"state": {state}, "code": {"fixture-code"}}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/callback?"+params.Encode(), nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	return res
}

func findGitHubTestCookie(t *testing.T, cookies []*http.Cookie, name string) *http.Cookie {
	t.Helper()
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}
	t.Fatalf("missing cookie %q", name)
	return nil
}
