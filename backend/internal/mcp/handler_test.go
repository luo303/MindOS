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

func TestCatalogFailureKeepsSafeReason(t *testing.T) {
	for _, testCase := range []struct {
		cause error
		want  string
	}{
		{platformmcp.ErrProtocolVersion, "协议版本"},
		{platformmcp.NewProtocolVersionError("2026-07-28"), "2026-07-28"},
		{platformmcp.ErrToolsCapability, "没有声明工具能力"},
		{platformmcp.ErrToolDirectory, "工具目录不符合"},
		{platformmcp.ErrResponseLimit, "超过 1 MiB"},
	} {
		upstream := fmt.Errorf("fixture-only-secret: %w", testCase.cause)
		mapped := httpError(safeRemoteError(upstream))
		if mapped.Code != "MCP_UPSTREAM_CATALOG" || !strings.Contains(mapped.Message, testCase.want) ||
			strings.Contains(mapped.Error(), "fixture-only-secret") {
			t.Errorf("cause %v mapped to %v, want safe message containing %q", testCase.cause, mapped, testCase.want)
		}
	}
}

func TestCatalogFailureDoesNotExposeArbitraryVersion(t *testing.T) {
	const upstream = "sensitive-upstream-detail"
	mapped := httpError(safeRemoteError(platformmcp.NewProtocolVersionError(upstream)))
	if mapped.Code != "MCP_UPSTREAM_CATALOG" || !strings.Contains(mapped.Message, "无法识别") ||
		strings.Contains(mapped.Error(), upstream) {
		t.Fatalf("invalid version must produce a safe diagnostic: %v", mapped)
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
