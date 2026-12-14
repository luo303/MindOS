package mcp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/httpx"
	"github.com/luo303/mindos/backend/internal/platform/oauth"
)

func (h *Handler) OAuthStart(c *gin.Context) {
	owner, id, ok := h.connection(c)
	if !ok {
		return
	}
	p, _ := auth.PrincipalFrom(c)
	c.Header("Cache-Control", "no-store")
	address, err := h.svc.BeginOAuth(c.Request.Context(), owner, p.SessionID, id)
	switch {
	case errors.Is(err, ErrOAuthIssuerRequired):
		httpx.Fail(c, &httpx.Error{Code: "MCP_OAUTH_ISSUER", Message: "MCP 授权服务需支持在回调中返回 Issuer（RFC 9207）", HTTPStatus: http.StatusBadGateway})
	case errors.Is(err, oauth.ErrDiscovery):
		message := "无法发现 MCP 授权服务，请检查端点和 Issuer"
		if errors.Is(err, context.DeadlineExceeded) {
			message = "发现 MCP 授权服务超时，请检查后端的网络和 DNS 后重试"
		}
		httpx.Fail(c, &httpx.Error{Code: "MCP_OAUTH_DISCOVERY", Message: message, HTTPStatus: http.StatusBadGateway})
	case errors.Is(err, oauth.ErrClient):
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("MCP 授权服务不支持当前客户端鉴权配置"))
	case err != nil:
		httpx.Fail(c, httpError(err))
	default:
		httpx.OK(c, gin.H{"authorization_url": address})
	}
}

func (h *Handler) OAuthCallback(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	path := "/settings?mcp_oauth=failed"
	stage := "callback_parameters"
	query, parseErr := url.ParseQuery(c.Request.URL.RawQuery)
	if parseErr == nil && len(query["state"]) == 1 && len(query["code"]) <= 1 && len(query["iss"]) <= 1 {
		code := query.Get("code")
		if query.Has("error") || query.Has("iss") && query.Get("iss") == "" {
			code = ""
		}
		providerConnectionID, err := h.svc.CompleteOAuth(c.Request.Context(), p.UserID, p.SessionID, query.Get("state"), code, query.Get("iss"))
		switch {
		case err == nil:
			path = "/settings?mcp_oauth=authorized"
			if providerConnectionID > 0 {
				path = fmt.Sprintf("/settings/mcp?mcp_oauth=authorized&mcp_connection_id=%d", providerConnectionID)
			}
			stage = ""
		case query.Has("error"):
			stage = "provider_error"
		case errors.Is(err, errOAuthCallbackIssuer):
			stage = "issuer"
		case errors.Is(err, oauth.ErrState):
			stage = "state"
		case errors.Is(err, oauth.ErrExchange), errors.Is(err, oauth.ErrInvalidGrant), errors.Is(err, oauth.ErrClient):
			stage = "token_exchange"
		default:
			stage = "local_grant"
		}
	}
	if stage != "" {
		// The access log ties this fixed stage to the request ID and omits the callback query.
		_ = c.Error(fmt.Errorf("mcp oauth callback failed: %s", stage))
	}
	c.Redirect(http.StatusSeeOther, path)
}

func (h *Handler) OAuthDisconnect(c *gin.Context) {
	owner, id, ok := h.connection(c)
	if !ok {
		return
	}
	view, err := h.svc.DisconnectOAuth(c.Request.Context(), owner, id)
	if err != nil {
		httpx.Fail(c, httpError(err))
		return
	}
	httpx.OK(c, view)
}
