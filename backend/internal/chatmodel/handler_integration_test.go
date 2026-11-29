package chatmodel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/httpx"
	"github.com/luo303/mindos/backend/internal/middleware"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestProbeHandlerProviderFailureIntegration(t *testing.T) {
	db, owner := setupChatModelDB(t)
	svc := newTestService(t, db)
	const message = "The configured API Key has expired"
	var probeErr error
	svc.prober = func(context.Context, *Resolved) (Probe, error) {
		return Probe{Model: "test-model", Reply: "ready"}, probeErr
	}
	created, err := svc.Create(t.Context(), owner, CreateInput{
		Name: "test", BaseURL: "https://provider.example/v1", Model: "test-model", APIKey: "secret-value",
	})
	if err != nil {
		t.Fatal(err)
	}
	core, logs := observer.New(zap.InfoLevel)
	router := gin.New()
	router.Use(middleware.RequestID(), middleware.Logger(zap.New(core)))
	router.POST("/chat-models/:id/test", func(ctx *gin.Context) {
		auth.SetPrincipal(ctx, auth.Principal{UserID: owner})
	}, NewHandler(svc).Test)
	path := fmt.Sprintf("/chat-models/%d/test", created.ID)

	success := httptest.NewRecorder()
	router.ServeHTTP(success, httptest.NewRequest(http.MethodPost, path, nil))
	if success.Code != http.StatusOK || !strings.Contains(success.Body.String(), `"reply":"ready"`) {
		t.Fatalf("successful probe: HTTP %d, body=%s", success.Code, success.Body)
	}
	probeErr = VendorCallError(http.StatusUnauthorized, message)
	failure := httptest.NewRecorder()
	router.ServeHTTP(failure, httptest.NewRequest(http.MethodPost, path, nil))
	var body httpx.Envelope
	if err := json.Unmarshal(failure.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if failure.Code != http.StatusBadGateway || body.Code != "UPSTREAM_FAILED" || body.Message != message || body.RequestID == "" {
		t.Fatalf("failed probe: HTTP %d, body=%+v", failure.Code, body)
	}
	logged := logs.FilterLevelExact(zap.ErrorLevel).All()
	if len(logged) != 1 {
		t.Fatalf("expected one error request log, got %d", len(logged))
	}
	diagnostic := fmt.Sprint(logged[0].ContextMap()["errors"])
	if strings.Contains(diagnostic, message) || !strings.Contains(diagnostic, "model_auth_failed (upstream HTTP 401)") {
		t.Fatalf("unexpected diagnostic: %q", diagnostic)
	}
}
