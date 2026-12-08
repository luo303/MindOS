package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"golang.org/x/oauth2"

	"github.com/luo303/mindos/backend/internal/httpx"
	"github.com/luo303/mindos/backend/internal/platform/oauth"
)

const (
	githubLoginPurpose  = "github_login"
	githubLinkPurpose   = "github_link"
	githubCallbackPath  = "/api/v1/auth/github/callback"
	githubBrowserCookie = "__Host-mindos_github_browser"
	githubBrowserTTL    = 10 * time.Minute
	githubTimeout       = 10 * time.Second
)

var errGitHubDisabled = &httpx.Error{
	Code: "GITHUB_DISABLED", Message: "此部署尚未启用 GitHub 登录", HTTPStatus: http.StatusServiceUnavailable,
}

var githubProvider = oauth.Provider{
	AuthorizationEndpoint: "https://github.com/login/oauth/authorize",
	TokenEndpoint:         "https://github.com/login/oauth/access_token",
	TokenAuthMethods:      []string{"client_secret_post"},
	PKCEMethods:           []string{"S256"},
}

type GitHubConfig struct {
	ClientID     string
	ClientSecret string
	Origin       string
}

type githubStateStore interface {
	Save(ctx context.Context, purpose, binding string, data any) (string, error)
	Take(ctx context.Context, purpose, binding, state string, dst any) error
}

type githubFlow struct {
	client *oauth.Client
	store  githubStateStore
	creds  oauth.Credentials
	origin string
	secure bool
}

type githubState struct {
	ClientID    string `json:"client_id"`
	RedirectURI string `json:"redirect_uri"`
	Verifier    string `json:"verifier"`
}

// WithGitHub accepts the deployment's restricted HTTPS client and shared
// OAuth state store. Provider URLs are fixed by the GitHub integration.
func (h *Handler) WithGitHub(client *oauth.Client, store *oauth.Store, cfg GitHubConfig) *Handler {
	h.github = nil
	if client == nil || client.HTTP == nil || store == nil ||
		strings.TrimSpace(cfg.ClientID) == "" || strings.TrimSpace(cfg.ClientSecret) == "" {
		return h
	}
	origin, err := url.Parse(cfg.Origin)
	if err != nil || origin.Hostname() == "" || origin.User != nil ||
		origin.ForceQuery || origin.RawQuery != "" || strings.Contains(cfg.Origin, "#") ||
		origin.EscapedPath() != "" && origin.EscapedPath() != "/" ||
		origin.Scheme != "https" && (origin.Scheme != "http" || h.secure) {
		return h
	}
	httpClient := *client.HTTP
	httpClient.Jar = nil
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if httpClient.Timeout <= 0 || httpClient.Timeout > githubTimeout {
		httpClient.Timeout = githubTimeout
	}
	publicOrigin := origin.Scheme + "://" + origin.Host
	publicOriginKey, _ := originKey(publicOrigin)
	h.github = &githubFlow{
		client: &oauth.Client{HTTP: &httpClient}, store: store, origin: publicOriginKey, secure: h.secure || origin.Scheme == "https",
		creds: oauth.Credentials{
			ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret,
			RedirectURI: publicOrigin + githubCallbackPath,
		},
	}
	return h
}

func (h *Handler) GitHubStatus(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	httpx.OK(c, gin.H{"enabled": h.github != nil})
}

func (h *Handler) GitHubStart(c *gin.Context) {
	h.startGitHub(c, githubLoginPurpose, rand.Text())
}

func (h *Handler) GitHubLinkStatus(c *gin.Context) {
	p, ok := PrincipalFrom(c)
	if !ok || p.UserID <= 0 {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	c.Header("Cache-Control", "no-store")
	linked := false
	if h.github != nil {
		var err error
		linked, err = h.svc.githubLinked(c.Request.Context(), p.UserID)
		if err != nil {
			httpx.Fail(c, httpx.ErrInternal)
			return
		}
	}
	httpx.OK(c, gin.H{"linked": linked})
}

func (h *Handler) GitHubLink(c *gin.Context) {
	p, ok := PrincipalFrom(c)
	if !ok || p.UserID <= 0 || p.SessionID <= 0 {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	h.startGitHub(c, githubLinkPurpose, githubSessionBinding(p))
}

func (h *Handler) startGitHub(c *gin.Context, purpose, binding string) {
	c.Header("Cache-Control", "no-store")
	flow := h.github
	if flow == nil {
		httpx.Fail(c, errGitHubDisabled)
		return
	}
	// The browser must start on the origin that will receive its host-only cookie.
	if browserOrigin := c.GetHeader("Origin"); browserOrigin != "" {
		key, ok := originKey(browserOrigin)
		if !ok || key != flow.origin {
			httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("请打开 %s 后重新发起 GitHub 授权", flow.origin))
			return
		}
	}
	if !h.githubLimiter.Allow(c.ClientIP()) {
		httpx.Fail(c, httpx.ErrAccountLocked.WithMessage("GitHub 登录请求过于频繁，请稍后再试"))
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), githubTimeout)
	defer cancel()
	creds := flow.creds
	if purpose == githubLoginPurpose && h.svc.registrationOpen {
		creds.Scopes = []string{"user:email"}
	}
	stored := githubState{ClientID: creds.ClientID, RedirectURI: creds.RedirectURI, Verifier: oauth2.GenerateVerifier()}
	state, err := flow.store.Save(ctx, purpose, binding, stored)
	if err != nil {
		httpx.Fail(c, httpx.ErrInternal)
		return
	}
	authorizationURL, err := oauth.AuthorizationURL(githubProvider, creds, purpose+"."+state, stored.Verifier)
	if err != nil {
		httpx.Fail(c, httpx.ErrServiceUnavailable.WithMessage("GitHub 登录客户端配置不可用"))
		return
	}
	if purpose == githubLoginPurpose {
		flow.setBrowser(c, binding, int(githubBrowserTTL/time.Second))
	}
	httpx.OK(c, gin.H{"authorization_url": authorizationURL})
}

func (h *Handler) GitHubCallback(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	query, parseErr := url.ParseQuery(c.Request.URL.RawQuery)
	purpose, state, ok := strings.Cut(query.Get("state"), ".")
	target := "/login?github=failed"
	if purpose == githubLinkPurpose {
		target = "/settings?github=failed"
	}
	var res *SessionResult
	var err error = oauth.ErrState
	stage := "callback_parameters"
	if parseErr == nil && ok && len(query["state"]) == 1 {
		res, stage, err = h.completeGitHub(c, query, purpose, state)
	}
	switch {
	case err == nil && purpose == githubLinkPurpose:
		target = "/settings?github=linked"
	case err == nil:
		h.setCookie(c, res)
		target = "/"
	case purpose == githubLoginPurpose && errors.Is(err, ErrRegistrationClosed):
		target = "/login?github=registration_closed"
	case purpose == githubLoginPurpose && errors.Is(err, ErrEmailTaken):
		target = "/login?github=email_taken"
	default:
		h.svc.log.Warn("github oauth callback failed",
			zap.String("request_id", httpx.RequestID(c)), zap.String("stage", stage))
	}
	c.Redirect(http.StatusSeeOther, target)
}

func (h *Handler) completeGitHub(c *gin.Context, query url.Values, purpose, state string) (*SessionResult, string, error) {
	flow := h.github
	if flow == nil {
		return nil, "disabled", errGitHubDisabled
	}
	if state == "" || len(state) > 128 {
		return nil, "callback_parameters", oauth.ErrState
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), githubTimeout)
	defer cancel()
	var binding string
	var principal Principal
	switch purpose {
	case githubLoginPurpose:
		cookie, err := c.Request.Cookie(flow.browserCookie().Name)
		if err != nil || cookie.Value == "" || len(cookie.Value) > 128 {
			return nil, "browser_cookie", oauth.ErrState
		}
		binding = cookie.Value
	case githubLinkPurpose:
		cookie, err := c.Request.Cookie(CookieName)
		if err != nil {
			return nil, "link_session", ErrSessionInvalid
		}
		principal, err = h.svc.Authenticate(ctx, cookie.Value)
		if err != nil {
			return nil, "link_session", err
		}
		binding = githubSessionBinding(principal)
	default:
		return nil, "callback_parameters", oauth.ErrState
	}
	var stored githubState
	if err := flow.store.Take(ctx, purpose, binding, state, &stored); err != nil {
		return nil, "state", err
	}
	if purpose == githubLoginPurpose {
		flow.setBrowser(c, "", -1)
	}
	if stored.ClientID != flow.creds.ClientID || stored.RedirectURI != flow.creds.RedirectURI {
		return nil, "client_config", oauth.ErrState
	}
	if query.Has("error") || len(query["code"]) != 1 || query.Get("code") == "" {
		return nil, "callback_parameters", oauth.ErrState
	}
	tokens, err := flow.client.Exchange(ctx, githubProvider, flow.creds, query.Get("code"), stored.Verifier)
	if err != nil {
		return nil, "token_exchange", err
	}
	id, err := flow.userID(ctx, tokens.AccessToken)
	if err != nil {
		return nil, "github_user", err
	}
	if purpose == githubLinkPurpose {
		return nil, "local_account", h.svc.githubLink(ctx, principal, id)
	}
	userAgent, clientIP := c.Request.UserAgent(), c.ClientIP()
	result, err := h.svc.githubSignIn(ctx, id, userAgent, clientIP)
	if !errors.Is(err, errGitHubUnlinked) {
		return result, "local_account", err
	}
	if !h.svc.registrationOpen {
		return nil, "local_account", ErrRegistrationClosed
	}
	email, err := flow.primaryEmail(ctx, tokens.AccessToken)
	if err != nil {
		return nil, "github_email", err
	}
	result, err = h.svc.githubRegister(ctx, id, email, userAgent, clientIP)
	return result, "local_account", err
}

func githubSessionBinding(p Principal) string {
	return strconv.FormatInt(p.UserID, 10) + ":" + strconv.FormatInt(p.SessionID, 10)
}

func (f *githubFlow) browserCookie() http.Cookie {
	cookie := http.Cookie{HttpOnly: true, Secure: f.secure, SameSite: http.SameSiteLaxMode}
	if f.secure {
		cookie.Name, cookie.Path = githubBrowserCookie, "/"
	} else {
		cookie.Name, cookie.Path = "mindos_github_browser", githubCallbackPath
	}
	return cookie
}

func (f *githubFlow) setBrowser(c *gin.Context, value string, maxAge int) {
	cookie := f.browserCookie()
	cookie.Value, cookie.MaxAge = value, maxAge
	http.SetCookie(c.Writer, &cookie)
}
