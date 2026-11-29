package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/luo303/mindos/backend/internal/chatmodel"
)

func TestProbeProviderFailure(t *testing.T) {
	const secret = "short.secret+/="
	for _, test := range []struct {
		name, body, want string
		status           int
	}{
		{"auth", `{"error":{"message":"Key short.secret+/= was revoked","private":"do-not-expose"}}`, "Key *** was revoked", 401},
		{"proxy quota", `{"message":"Monthly quota exhausted","private":"do-not-expose"}`, "Monthly quota exhausted", 429},
		{"non-json gateway", `<html>do-not-expose</html>`, "模型厂商服务异常，请稍后重试", 502},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(test.status)
				_, _ = fmt.Fprint(writer, test.body)
			}))
			defer server.Close()
			_, err := Probe(t.Context(), &chatmodel.Resolved{BaseURL: server.URL, Model: "test", APIKey: secret})
			if err == nil {
				t.Fatal("probe unexpectedly succeeded")
			}
			var failure *chatmodel.CallError
			if !errors.As(err, &failure) || !failure.FromVendor || failure.Status != test.status || failure.Message != test.want {
				t.Fatalf("unexpected failure: %+v, category=%v", failure, err)
			}
			if diagnostic := fmt.Sprintf("%+v", err); strings.Contains(diagnostic, secret) || strings.Contains(diagnostic, "do-not-expose") {
				t.Errorf("unsafe diagnostic: %s", diagnostic)
			}
		})
	}
}

func TestStreamProviderFailureAfterFirstChunk(t *testing.T) {
	const secret = "my.provider.secret"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello\"}}]}\n\n")
		writer.(http.Flusher).Flush()
		_, _ = fmt.Fprint(writer, "data: {\"error\":{\"message\":\"Token my.provider.secret expired\"}}\n\n")
	}))
	defer server.Close()
	client, err := NewChatModel(t.Context(), ChatModelConfig{BaseURL: server.URL, Model: "test", APIKey: secret})
	if err != nil {
		t.Fatal(err)
	}
	stream, err := client.Stream(context.Background(), []*schema.Message{schema.UserMessage("test")})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if msg, err := stream.Recv(); err != nil || msg.Content != "hello" {
		t.Fatalf("first chunk: %+v, %v", msg, err)
	}
	_, err = stream.Recv()
	var failure *chatmodel.CallError
	if !errors.As(err, &failure) || failure.Message != "Token *** expired" {
		t.Fatalf("unexpected stream failure: %+v, category=%v", failure, err)
	}
}

func TestNormalizeModelTransportErrors(t *testing.T) {
	for _, test := range []struct {
		cause error
		code  string
	}{
		{cause: context.DeadlineExceeded, code: "timeout"},
		{cause: &net.DNSError{Err: "lookup failed", Name: "private.internal"}, code: "model_connection_failed"},
	} {
		err := normalizeModelError(test.cause, "")
		var failure *chatmodel.CallError
		if !errors.As(err, &failure) || failure.Code != test.code || failure.Message == "" || !failure.Retryable || err.Error() != test.code {
			t.Fatalf("unexpected failure: %+v, category=%v", failure, err)
		}
	}
	if err := normalizeModelError(context.Canceled, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
}
