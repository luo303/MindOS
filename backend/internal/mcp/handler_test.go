package mcp

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/auth"
	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
)

func TestRefreshRejectsCallerSuppliedTarget(t *testing.T) {
	engine := gin.New()
	h := NewHandler(&Service{enabled: true})
	engine.POST("/connections/:id/refresh", func(c *gin.Context) {
		auth.SetPrincipal(c, auth.Principal{UserID: 2})
		c.Next()
	}, h.Refresh)
	req := httptest.NewRequest(http.MethodPost, "/connections/3/refresh",
		strings.NewReader(`{"endpoint":"https://other.example","bearer_token":"fixture-only-secret"}`))
	res := httptest.NewRecorder()
	engine.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest || strings.Contains(res.Body.String(), "fixture-only-secret") {
		t.Fatalf("status = %d, body = %s", res.Code, res.Body.String())
	}
}

func TestHTTPErrorDropsDetailsIncludingWrappedUpstreamErrors(t *testing.T) {
	secret := "fixture-only-secret"
	for _, err := range []error{
		errors.New(secret),
		fmt.Errorf("%s: %w", secret, platformmcp.ErrAuthentication),
	} {
		if mapped := httpError(err); mapped == nil || strings.Contains(mapped.Error(), secret) || errors.Is(mapped, err) {
			t.Fatalf("mapping exposes raw error: %v", mapped)
		}
	}
}
