package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/httpx"
)

type denyLimiter struct {
	retryAfter time.Duration
}

func (d denyLimiter) Allow(context.Context, string) (bool, time.Duration) {
	return false, d.retryAfter
}

func TestAuthRateLimitReturns429WithRetryAfter(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name   string
		route  string
		setup  func(*Handler)
		method string
		body   string
	}{
		{
			name:   "login",
			route:  "/login",
			method: http.MethodPost,
			body:   `{"email":"a@b.com","password":"x"}`,
			setup:  func(*Handler) {},
		},
		{
			name:   "register",
			route:  "/register",
			method: http.MethodPost,
			body:   `{"email":"a@b.com","password":"x"}`,
			setup:  func(*Handler) {},
		},
		{
			name:   "github",
			route:  "/github/start",
			method: http.MethodPost,
			body:   "",
			setup: func(h *Handler) {
				// 限流在 flow 判空和 Origin 校验之后，但不访问 store。
				h.github = &githubFlow{origin: "http://localhost:5173"}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			limiters := Limiters{
				Login:    denyLimiter{retryAfter: 1500 * time.Millisecond},
				Register: denyLimiter{retryAfter: 1500 * time.Millisecond},
				GitHub:   denyLimiter{retryAfter: 1500 * time.Millisecond},
			}
			handler := NewHandlerWithLimiters(nil, true, limiters)
			tc.setup(handler)

			engine := gin.New()
			switch tc.route {
			case "/login":
				engine.POST(tc.route, handler.Login)
			case "/register":
				engine.POST(tc.route, handler.Register)
			case "/github/start":
				engine.POST(tc.route, handler.GitHubStart)
			}

			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(tc.method, tc.route, strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			engine.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusTooManyRequests {
				t.Fatalf("status = %d, want %d", recorder.Code, http.StatusTooManyRequests)
			}
			if got := recorder.Header().Get("Retry-After"); got != "2" {
				t.Fatalf("Retry-After = %q, want 2 seconds", got)
			}

			var envelope httpx.Envelope
			if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			if envelope.Code != httpx.ErrRateLimited.Code {
				t.Fatalf("code = %q, want %q", envelope.Code, httpx.ErrRateLimited.Code)
			}
		})
	}
}
