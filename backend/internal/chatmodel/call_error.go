package chatmodel

import (
	"context"
	"fmt"
)

// CallError 将给用户看的提示与可记录的诊断分开，不持有原始 SDK 错误或响应体。
type CallError struct {
	Code       string
	Message    string
	Retryable  bool
	FromVendor bool
	Status     int
}

// Error 只输出稳定分类和状态码；厂商文案可能回显请求内容，不写入诊断日志。
func (err *CallError) Error() string {
	if err.Status > 0 {
		return fmt.Sprintf("%s (upstream HTTP %d)", err.Code, err.Status)
	}
	return err.Code
}

// Is 保留超时在错误链中的语义，不需要继续持有可能含请求地址的网络错误。
func (err *CallError) Is(target error) bool {
	return target == context.DeadlineExceeded && err.Code == "timeout"
}

// VendorCallError 根据厂商状态分类；message 必须已在客户端边界脱敏。
func VendorCallError(status int, message string) *CallError {
	failure := &CallError{FromVendor: true, Status: status, Retryable: true}
	switch {
	case status == 401 || status == 403:
		failure.Code, failure.Message, failure.Retryable = "model_auth_failed", "模型服务鉴权失败，请检查 API Key 和模型访问权限", false
	case status == 400 || status == 404 || status == 422:
		failure.Code, failure.Message, failure.Retryable = "model_bad_request", "模型请求被拒绝，请检查模型名、服务地址和请求参数", false
	case status == 402 || status == 429:
		failure.Code, failure.Message = "model_rate_limited", "模型服务限流或额度不足，请检查额度或稍后重试"
		failure.Retryable = status == 429
	case status == 408 || status >= 500:
		failure.Code, failure.Message = "model_unavailable", "模型厂商服务异常，请稍后重试"
	default:
		failure.Code, failure.Message = "upstream_error", "模型服务返回了无法识别的错误，请检查模型配置或稍后重试"
	}
	if message != "" {
		failure.Message = message
	}
	return failure
}
