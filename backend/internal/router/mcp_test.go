package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/httpx"
	"github.com/luo303/mindos/backend/internal/mcp"
)

func TestMCPRoutesRequireSessionOriginAndOptIn(t *testing.T) {
	engine := gin.New()
	Register(engine, Deps{
		MCP:         mcp.NewHandler(&mcp.Service{}),
		CheckOrigin: auth.CheckOrigin(nil, nil),
		RequireSession: func(c *gin.Context) {
			if c.GetHeader("X-Test-Session") == "" {
				httpx.Abort(c, httpx.ErrAuthRequired)
				return
			}
			auth.SetPrincipal(c, auth.Principal{UserID: 1})
			c.Next()
		},
	})
	for _, route := range []struct{ method, path string }{
		{"GET", "/mcp/providers"},
		{"GET", "/mcp/connections"},
		{"POST", "/mcp/connections"},
		{"PATCH", "/mcp/connections/1"},
		{"DELETE", "/mcp/connections/1"},
		{"POST", "/mcp/connections/1/refresh"},
		{"PATCH", "/mcp/connections/1/tools/2"},
	} {
		for _, attempt := range []struct {
			session, origin string
			status          int
			code            string
		}{
			{"", "", http.StatusUnauthorized, "AUTH_REQUIRED"},
			{"test", "https://foreign.example", http.StatusForbidden, "AUTH_ORIGIN_MISMATCH"},
			{"test", "", http.StatusServiceUnavailable, "MCP_DISABLED"},
		} {
			if route.method == http.MethodGet && attempt.origin != "" {
				continue
			}
			req := httptest.NewRequest(route.method, "/api/v1"+route.path, nil)
			req.Header.Set("Origin", attempt.origin)
			req.Header.Set("X-Test-Session", attempt.session)
			res := httptest.NewRecorder()
			engine.ServeHTTP(res, req)
			if res.Code != attempt.status || !strings.Contains(res.Body.String(), attempt.code) {
				t.Errorf("%s %s: got %d %s, want %d %s", route.method, route.path,
					res.Code, res.Body.String(), attempt.status, attempt.code)
			}
		}
	}
}
