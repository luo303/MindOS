package memory

import (
	"context"
	"errors"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/chatmodel"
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
}

// NewExtractor 创建共享的后台提炼器；单进程最多一项，并非聊天并发上限。
func NewExtractor(sources SourceReader, models *chatmodel.Service, preferences *Service) *Extractor {
	return &Extractor{sources: sources, models: models, preferences: preferences, parallel: make(chan struct{}, 1)}
}

func generateExtraction(ctx context.Context, target *chatmodel.Resolved, prompt, input string) (string, error) {
	modelCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	config := agent.FromResolved(target, 20*time.Second)
	limit := 1200
	if config.MaxTokens == nil || *config.MaxTokens > limit {
		config.MaxTokens = &limit
	}
	model, err := agent.NewChatModel(modelCtx, config)
	if err != nil {
		return "", errors.New("construct memory extraction model failed")
	}
	result, err := model.Generate(modelCtx, []*schema.Message{schema.SystemMessage(prompt), schema.UserMessage(input)})
	if err != nil || result == nil {
		return "", errors.New("memory extraction model call failed")
	}
	return result.Content, nil
}
