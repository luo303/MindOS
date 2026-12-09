package chatmodel

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

func normalizeModel(name, baseURL, model string) (string, string, string, error) {
	name = strings.TrimSpace(name)
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	model = strings.TrimSpace(model)

	switch {
	case name == "":
		return "", "", "", fmt.Errorf("%w: name is required", ErrInvalidInput)
	case utf8.RuneCountInString(name) > 64:
		return "", "", "", fmt.Errorf("%w: name must be at most 64 characters", ErrInvalidInput)
	case baseURL == "":
		return "", "", "", fmt.Errorf("%w: base_url is required", ErrInvalidInput)
	case !strings.HasPrefix(baseURL, "https://") && !strings.HasPrefix(baseURL, "http://"):
		return "", "", "", fmt.Errorf("%w: base_url must start with http:// or https://", ErrInvalidInput)
	case utf8.RuneCountInString(baseURL) > 512:
		return "", "", "", fmt.Errorf("%w: base_url is too long", ErrInvalidInput)
	case model == "":
		return "", "", "", fmt.Errorf("%w: model is required", ErrInvalidInput)
	case utf8.RuneCountInString(model) > 128:
		return "", "", "", fmt.Errorf("%w: model must be at most 128 characters", ErrInvalidInput)
	}
	return name, baseURL, model, nil
}

func validateOptions(temperature *float32, maxTokens, contextWindow *int) error {
	if temperature != nil && (*temperature < 0 || *temperature > 2) {
		return fmt.Errorf("%w: temperature must be between 0 and 2", ErrInvalidInput)
	}
	if maxTokens != nil && *maxTokens <= 0 {
		return fmt.Errorf("%w: max_tokens must be positive", ErrInvalidInput)
	}
	if contextWindow != nil && (*contextWindow <= 0 || int64(*contextWindow) > 2147483647) {
		return fmt.Errorf("%w: context_window must be a positive 32-bit integer", ErrInvalidInput)
	}
	if maxTokens != nil && contextWindow != nil && int64(*maxTokens) >= int64(*contextWindow) {
		return fmt.Errorf("%w: max_tokens must be smaller than context_window", ErrInvalidInput)
	}
	return nil
}

func validateKey(key string) error {
	if utf8.RuneCountInString(key) > 512 {
		return fmt.Errorf("%w: api_key is too long", ErrInvalidInput)
	}
	return nil
}

// 短 Key 隐藏尾号，避免泄露过多内容。
func hintOf(key string) string {
	if len(key) <= 8 {
		return ""
	}
	return key[len(key)-4:]
}
