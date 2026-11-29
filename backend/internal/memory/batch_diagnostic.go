package memory

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/luo303/mindos/backend/internal/chatmodel"
	"go.uber.org/zap"
)

// batchFailure 保留错误链用于程序判断，但日志和 outbox 只写阶段、分类和状态码。
// 不能直接输出 SDK 错误：它可能带上游 URL、原始响应或被回显的会话内容。
type batchFailure struct {
	stage  string
	reason string
	status int
	cause  error
}

func (failure *batchFailure) Error() string {
	if failure.status != 0 {
		return fmt.Sprintf("memory batch stage=%s reason=%s status=%d", failure.stage, failure.reason, failure.status)
	}
	return fmt.Sprintf("memory batch stage=%s reason=%s", failure.stage, failure.reason)
}

func (failure *batchFailure) Unwrap() error { return failure.cause }

func batchError(stage, reason string, cause error) *batchFailure {
	switch {
	case errors.Is(cause, context.DeadlineExceeded):
		reason = "timeout"
	case errors.Is(cause, context.Canceled):
		reason = "canceled"
	}
	return &batchFailure{stage: stage, reason: reason, cause: cause}
}

func modelCallError(err error) error {
	failure := batchError("model_call", "model_call_failed", err)
	if failure.reason != "model_call_failed" {
		return failure
	}
	var callErr *chatmodel.CallError
	if errors.As(err, &callErr) {
		switch {
		case callErr.FromVendor:
			failure.reason, failure.status = "upstream_http", callErr.Status
		case callErr.Code == "model_connection_failed":
			failure.reason = "transport"
		}
	} else {
		var transport net.Error
		if errors.As(err, &transport) {
			failure.reason = "transport"
			if transport.Timeout() {
				failure.reason = "timeout"
			}
		}
	}
	return failure
}

type batchDiagnostic struct {
	log                                       *zap.Logger
	outcome                                   string
	turns, eligible, related, proposed, valid int
	modelID                                   int64
	inputBytes, outputBytes, maxTokens        int
	modelElapsed                              time.Duration
	finishReason                              string
	promptTokens, completionTokens            int
	writes                                    batchWrites
}

func (trace *batchDiagnostic) finish(elapsed time.Duration, err error) {
	fields := []zap.Field{
		zap.Duration("elapsed", elapsed), zap.String("outcome", trace.outcome),
		zap.Int("turns", trace.turns), zap.Int("eligible_turns", trace.eligible), zap.Int("related_memories", trace.related),
		zap.Int("proposed", trace.proposed), zap.Int("valid_proposals", trace.valid),
		zap.Int("saved_memories", trace.writes.saved), zap.Int("pending_candidates", trace.writes.pending),
	}
	if trace.modelID != 0 {
		fields = append(fields, zap.Int64("model_config_id", trace.modelID))
	}
	if trace.maxTokens != 0 {
		fields = append(fields, zap.Duration("model_elapsed", trace.modelElapsed), zap.Duration("model_timeout", extractionTimeout),
			zap.Int("max_tokens", trace.maxTokens), zap.Int("input_bytes", trace.inputBytes), zap.Int("output_bytes", trace.outputBytes),
			zap.String("finish_reason", trace.finishReason), zap.Int("prompt_tokens", trace.promptTokens), zap.Int("completion_tokens", trace.completionTokens))
	}
	if err != nil {
		var failure *batchFailure
		if errors.As(err, &failure) {
			fields = append(fields, zap.String("stage", failure.stage), zap.String("reason", failure.reason))
			if failure.status != 0 {
				fields = append(fields, zap.Int("upstream_status", failure.status))
			}
		}
		trace.log.Warn("memory batch failed", append(fields, zap.Error(err))...)
		return
	}
	trace.log.Info("memory batch finished", fields...)
}
