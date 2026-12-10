package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/luo303/mindos/backend/internal/httpx"
	"github.com/luo303/mindos/backend/internal/middleware"
	"github.com/luo303/mindos/backend/internal/migrate"
	"github.com/luo303/mindos/backend/internal/outbox"
	"github.com/luo303/mindos/backend/internal/platform"
	"github.com/luo303/mindos/backend/internal/testsupport"
	"github.com/luo303/mindos/backend/migrations"
)

func TestRelayPublisherTreatsDisconnectedManagerAsQueueUnavailable(t *testing.T) {
	publisher := relayPublisher{rabbit: platform.NewRabbitManager(platform.RabbitOptions{}, nil)}
	err := publisher.Publish(t.Context(), *outbox.New("document.import", "42", map[string]any{"document_id": 42}))
	if !errors.Is(err, outbox.ErrQueueUnavailable) {
		t.Fatalf("publish offline = %v, want queue unavailable", err)
	}
}

func TestAgentSchemaRejectsMissingRetirementGuard(t *testing.T) {
	db := testsupport.NewDatabase(t, "agent_schema")
	runner := migrate.New(db, migrations.FS)
	if err := runner.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	status, err := runner.Version(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyAgentSchema(t.Context(), db, status); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `ALTER TABLE agent_approvals DISABLE TRIGGER agent_approvals_native_writes_only`); err != nil {
		t.Fatal(err)
	}
	if err := verifyAgentSchema(t.Context(), db, status); err == nil {
		t.Fatal("clean migration version without an enabled guard must not start")
	}
}

func TestServerRequiresModelContextWindowSchema(t *testing.T) {
	ctx := t.Context()
	db := testsupport.NewDatabase(t, "oauth_startup")
	runner := migrate.New(db, migrations.FS)
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	for {
		status, err := runner.Version(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if status.Version == 37 {
			break
		}
		if status.Version < 37 {
			t.Fatalf("expected migration 0037 to be available, reached %d", status.Version)
		}
		if err := runner.Down(ctx); err != nil {
			t.Fatal(err)
		}
	}
	gormDB := testsupport.NewGorm(t, db)
	if _, err := checkDatabaseSchema(ctx, gormDB, zap.NewNop(), false); err == nil || !strings.Contains(err.Error(), "0038") {
		t.Fatalf("expected context window migration upgrade message: %v", err)
	}
	if err := runner.Down(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := checkDatabaseSchema(ctx, gormDB, zap.NewNop(), true); err == nil || !strings.Contains(err.Error(), "0037") {
		t.Fatalf("expected OAuth migration upgrade message: %v", err)
	}
}

// TestPanicRequestStillWritesAccessLog 守住中间件装配顺序。
//
// 旧顺序 RequestID → Recovery → Logger 下，Handler panic 会跳过 Logger
// 写在 c.Next() 之后的访问日志；服务端虽然返回 500，却查不到这次请求。
// 这个测试必须通过真实的 newEngine 装配，不能自己另写一遍 Use(...)，
// 否则 main.go 的顺序被改坏时测试仍然会通过。
func TestPanicRequestStillWritesAccessLog(t *testing.T) {
	gin.SetMode(gin.TestMode)

	core, recorded := observer.New(zapcore.DebugLevel)
	log := zap.New(core)
	engine := newEngine(log)
	engine.GET("/panic", func(*gin.Context) {
		panic("test panic")
	})

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/panic", nil)
	engine.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}

	accessLogs := recorded.FilterMessage("http request").All()
	if len(accessLogs) != 1 {
		t.Fatalf("got %d access logs, want 1", len(accessLogs))
	}
	if accessLogs[0].Level != zapcore.ErrorLevel {
		t.Fatalf("access log level = %s, want error", accessLogs[0].Level)
	}

	accessFields := accessLogs[0].ContextMap()
	if status, ok := accessFields["status"].(int64); !ok || status != http.StatusInternalServerError {
		t.Fatalf("access log status = %v, want 500", accessFields["status"])
	}
	requestID, _ := accessFields["request_id"].(string)
	if requestID == "" {
		t.Fatal("access log request_id is empty")
	}
	if got := recorder.Header().Get(middleware.RequestIDHeader); got != requestID {
		t.Fatalf("response request id = %q, log request id = %q", got, requestID)
	}

	panicLogs := recorded.FilterMessage("panic recovered").All()
	if len(panicLogs) != 1 {
		t.Fatalf("got %d panic logs, want 1", len(panicLogs))
	}
	if got := panicLogs[0].ContextMap()["request_id"]; got != requestID {
		t.Fatalf("panic log request_id = %v, want %s", got, requestID)
	}
	if got := panicLogs[0].ContextMap()["panic"]; got != "test panic" {
		t.Fatalf("panic reason missing in log: %v", got)
	}

	var envelope httpx.Envelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if envelope.Code != httpx.ErrInternal.Code {
		t.Fatalf("response code = %q, want %q", envelope.Code, httpx.ErrInternal.Code)
	}
	if envelope.Message != httpx.ErrInternal.Message {
		t.Fatalf("response should only display a public message: %q", envelope.Message)
	}
	if envelope.RequestID != requestID {
		t.Fatalf("response request_id = %q, want %q", envelope.RequestID, requestID)
	}
	if strings.Contains(recorder.Body.String(), "test panic") {
		t.Fatal("non-dev response must not expose panic details")
	}
}
