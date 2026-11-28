package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luo303/mindos/backend/internal/chatmodel"
	"go.uber.org/zap"
)

func TestGenerateExtractionReportsSafeFailures(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"rate_limit", 429, `{"error":{"message":"private-body and secret-key-123"}}`, "upstream_http status=429"},
		{"output_limit", 200, `{"choices":[{"message":{"role":"assistant","content":"[]"},"finish_reason":"length"}]}`, "output_truncated"},
		{"no_text", 200, `{"choices":[{"message":{"role":"assistant","reasoning_content":"private-body"},"finish_reason":"stop"}]}`, "empty_output"},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				var payload struct {
					Stream    bool `json:"stream"`
					MaxTokens int  `json:"max_tokens"`
				}
				if err := json.NewDecoder(request.Body).Decode(&payload); err != nil || payload.Stream || payload.MaxTokens != 2400 || request.URL.Path != "/chat/completions" {
					t.Errorf("unexpected extraction request: path=%q options=%+v err=%v", request.URL.Path, payload, err)
				}
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(test.status)
				_, _ = fmt.Fprint(writer, test.body)
			}))
			defer provider.Close()
			_, err := generateExtraction(context.Background(), &chatmodel.Resolved{BaseURL: provider.URL, Model: "fixture", APIKey: "secret-key-123"}, "test", "synthetic", &batchDiagnostic{log: zap.NewNop()})
			if err == nil || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "private-body") || strings.Contains(err.Error(), "secret-key-123") {
				t.Fatalf("want safe diagnostic %q, got %v", test.want, err)
			}
		})
	}
}

func TestGenerateExtractionHonorsLowerConfiguredLimit(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			MaxTokens int `json:"max_tokens"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil || payload.MaxTokens != 900 {
			t.Errorf("max_tokens = %d, err = %v", payload.MaxTokens, err)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(writer, `{"choices":[{"message":{"role":"assistant","content":"[]"},"finish_reason":"stop"}]}`)
	}))
	defer provider.Close()
	limit := 900
	output, err := generateExtraction(context.Background(), &chatmodel.Resolved{BaseURL: provider.URL, Model: "fixture", MaxTokens: &limit}, "test", "synthetic", &batchDiagnostic{log: zap.NewNop()})
	if err != nil || output != "[]" {
		t.Fatalf("generate: %q, %v", output, err)
	}
}

func TestGenerateExtractionPreservesDeadline(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		<-time.After(150 * time.Millisecond)
		_, _ = fmt.Fprint(writer, `{"choices":[]}`)
	}))
	defer provider.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := generateExtraction(ctx, &chatmodel.Resolved{BaseURL: provider.URL, Model: "fixture"}, "test", "synthetic", &batchDiagnostic{log: zap.NewNop()})
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "reason=timeout") {
		t.Fatalf("deadline lost: %v", err)
	}
}
