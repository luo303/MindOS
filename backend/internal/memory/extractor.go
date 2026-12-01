package memory

import (
	"context"
	"strings"
	"time"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/chatmodel"
	"go.uber.org/zap"
)

// SourceReader 只读同账号同会话内匹配的用户消息和已保存回答。
type SourceReader interface {
	ReadMemoryTurn(ctx context.Context, ownerID, conversationID, messageID, answerID int64) (Source, error)
}

// Source 将回答和用户证据分离，避免把助手推断写成事实。
type Source struct {
	Content   string
	Answer    string
	CreatedAt time.Time
}

func clipped(text string, limit int) string {
	runes := []rune(text)
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return text
}

// Extractor 是后台提炼任务，不由 SSE handler 调用。
type Extractor struct {
	sources     SourceReader
	models      *chatmodel.Service
	preferences *Service
	parallel    chan struct{}
	log         *zap.Logger
}

// NewExtractor 创建共享的后台提炼器；单进程最多一项，并非聊天并发上限。
func NewExtractor(sources SourceReader, models *chatmodel.Service, preferences *Service, log *zap.Logger) *Extractor {
	if log == nil {
		log = zap.NewNop()
	}
	return &Extractor{sources: sources, models: models, preferences: preferences, parallel: make(chan struct{}, 1), log: log}
}

const (
	extractionTimeout   = 60 * time.Second
	extractionMaxTokens = 2400
)

func generateExtraction(ctx context.Context, target *chatmodel.Resolved, prompt, input string, trace *batchDiagnostic) (string, error) {
	modelCtx, cancel := context.WithTimeout(ctx, extractionTimeout)
	defer cancel()
	config := agent.FromResolved(target, extractionTimeout)
	// 推理型上游也可能用这个额度计内部推理，不能按 JSON 成品长度估算。
	limit := extractionMaxTokens
	if config.MaxTokens == nil || *config.MaxTokens > limit {
		config.MaxTokens = &limit
	}
	trace.maxTokens, trace.inputBytes = *config.MaxTokens, len(prompt)+len(input)
	trace.log.Info("memory batch model started", zap.Int64("model_config_id", trace.modelID),
		zap.Duration("model_timeout", extractionTimeout), zap.Int("max_tokens", trace.maxTokens), zap.Int("input_bytes", trace.inputBytes))
	start := time.Now()
	result, err := agent.GenerateText(modelCtx, config, []agent.ModelMessage{
		{Role: "system", Content: prompt},
		{Role: "user", Content: input},
	})
	trace.modelElapsed = time.Since(start)
	if err != nil {
		return "", modelCallError(err)
	}
	trace.outputBytes = len(result.Message.Content)
	switch result.FinishReason {
	case "", "stop", "length", "content_filter", "tool_calls", "function_call":
		trace.finishReason = result.FinishReason
	default:
		trace.finishReason = "other"
	}
	if result.Usage != nil {
		trace.promptTokens, trace.completionTokens = int(result.Usage.PromptTokens), int(result.Usage.CompletionTokens)
	}
	switch trace.finishReason {
	case "length":
		return "", batchError("model_output", "output_truncated", nil)
	case "content_filter", "tool_calls", "function_call":
		return "", batchError("model_output", "unexpected_finish_reason", nil)
	}
	if strings.TrimSpace(result.Message.Content) == "" {
		return "", batchError("model_output", "empty_output", nil)
	}
	return result.Message.Content, nil
}
