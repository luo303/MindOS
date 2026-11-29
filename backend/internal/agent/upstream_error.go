package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	einoopenai "github.com/cloudwego/eino-ext/components/model/openai"
	openai "github.com/meguminnnnnnnnn/go-openai"

	"github.com/luo303/mindos/backend/internal/chatmodel"
)

var vendorSecretPattern = regexp.MustCompile(`(?i)\b(sk-[A-Za-z0-9_-]{6,}|(?:bearer\s+|(?:api[_ -]?key|access[_ -]?token|password|secret)\s*[:=]\s*["']?)[^\s"',;<>]+)`)

func normalizeModelError(err error, apiKey string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if status, message, ok := vendorErrorInfo(err); ok {
		return chatmodel.VendorCallError(status, cleanVendorMessage(message, apiKey))
	}
	var transport net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &transport) && transport.Timeout()) {
		return &chatmodel.CallError{Code: "timeout", Message: "模型调用超时，请稍后重试", Retryable: true}
	}
	if transport != nil {
		return &chatmodel.CallError{Code: "model_connection_failed", Message: "无法连接模型服务，请检查服务地址和网络连接", Retryable: true}
	}
	return &chatmodel.CallError{Code: "upstream_error", Message: "模型调用失败，请检查模型配置或稍后重试", Retryable: true}
}

// vendorErrorInfo 只读结构化 message。代理的 HTML、纯文本错误页和其他 JSON 字段都不回传。
func vendorErrorInfo(err error) (status int, message string, ok bool) {
	var wrapped *einoopenai.APIError
	if errors.As(err, &wrapped) {
		return wrapped.HTTPStatusCode, wrapped.Message, true
	}

	var reqErr *openai.RequestError
	if errors.As(err, &reqErr) {
		var response struct {
			Error   json.RawMessage `json:"error"`
			Message json.RawMessage `json:"message"`
		}
		if json.Unmarshal(reqErr.Body, &response) == nil {
			var nested struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(response.Error, &nested) == nil {
				message = nested.Message
			}
			if strings.TrimSpace(message) == "" {
				_ = json.Unmarshal(response.Message, &message)
			}
		}
		return reqErr.HTTPStatusCode, message, true
	}

	var apiErr *openai.APIError
	if errors.As(err, &apiErr) {
		return apiErr.HTTPStatusCode, apiErr.Message, true
	}

	return 0, "", false
}

func cleanVendorMessage(message, apiKey string) string {
	if apiKey != "" {
		message = strings.NewReplacer(url.QueryEscape(apiKey), "***", url.PathEscape(apiKey), "***", apiKey, "***").Replace(message)
	}
	message = strings.Map(func(ch rune) rune {
		if unicode.IsControl(ch) || unicode.Is(unicode.Cf, ch) {
			return ' '
		}
		return ch
	}, message)
	message = strings.Join(strings.Fields(message), " ")
	message = vendorSecretPattern.ReplaceAllString(message, "***")
	return truncateRunes(message, 300)
}
