package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"

	openai "github.com/meguminnnnnnnnn/go-openai"

	"github.com/luo303/mindos/backend/internal/chatmodel"
)

// ModelMessage 是不依赖请求 SDK 的模型消息；工具结果沿用模型分配的调用 ID。
type ModelMessage struct {
	Role            string      `json:"role"`
	Content         string      `json:"content,omitempty"`
	Calls           []ModelCall `json:"tool_calls,omitempty"`
	ToolCallID      string      `json:"tool_call_id,omitempty"`
	MemoryDefaults  bool        `json:"memory_defaults,omitempty"`
	ExternalOutcome string      `json:"external_outcome,omitempty"`
}

// ModelCall 表示已收齐 ID、名称和参数的工具调用。
type ModelCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ModelTool 是一次请求可向模型展示的工具定义，不包含执行权限。
type ModelTool struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

// ModelUsage 是提供方报告的用量；缺失用 nil 表示，不能等同于零。
type ModelUsage struct {
	PromptTokens     int64
	CompletionTokens int64
}

// ModelTurn 保存单次模型生成的结果，不包含 Agent 状态。
type ModelTurn struct {
	Message ModelMessage
	// Reasoning 是推理型模型返回的 reasoning_content；只用于展示，不进入后续请求。
	Reasoning    string
	Usage        *ModelUsage
	FinishReason string
}

type modelClient struct {
	client *openai.Client
	config ChatModelConfig
}

const (
	maxModelStreamBytes = 2 << 20
	maxModelToolParts   = 256
)

func newModelClient(cfg ChatModelConfig) *modelClient {
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultModelTimeout
	}
	config := openai.DefaultConfig(cfg.APIKey)
	if cfg.BaseURL != "" {
		config.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	}
	return &modelClient{client: openai.NewClientWithConfig(config), config: cfg}
}

func (client *modelClient) request(messages []ModelMessage, tools []ModelTool) openai.ChatCompletionRequest {
	request := openai.ChatCompletionRequest{Model: client.config.Model, Temperature: client.config.Temperature}
	if client.config.MaxTokens != nil {
		request.MaxTokens = *client.config.MaxTokens
	}
	for _, input := range messages {
		message := openai.ChatCompletionMessage{Role: input.Role, Content: input.Content, ToolCallID: input.ToolCallID}
		for _, call := range input.Calls {
			message.ToolCalls = append(message.ToolCalls, openai.ToolCall{
				ID: call.ID, Type: openai.ToolTypeFunction,
				Function: openai.FunctionCall{Name: call.Name, Arguments: call.Arguments},
			})
		}
		request.Messages = append(request.Messages, message)
	}
	for _, definition := range tools {
		request.Tools = append(request.Tools, openai.Tool{Type: openai.ToolTypeFunction, Function: &openai.FunctionDefinition{
			Name: definition.Name, Description: definition.Description, Parameters: definition.Parameters,
		}})
	}
	return request
}

// GenerateText 调用一次非流式模型，不进入 Agent 工具循环。
func GenerateText(ctx context.Context, config ChatModelConfig, messages []ModelMessage) (ModelTurn, error) {
	client := newModelClient(config)
	ctx, cancel := context.WithTimeout(ctx, client.config.Timeout)
	defer cancel()
	response, err := client.client.CreateChatCompletion(ctx, client.request(messages, nil))
	if err != nil {
		return ModelTurn{}, normalizeModelError(err, config.APIKey)
	}
	for _, choice := range response.Choices {
		if choice.Index == 0 {
			return ModelTurn{
				Message:   ModelMessage{Role: choice.Message.Role, Content: choice.Message.Content},
				Reasoning: choice.Message.ReasoningContent,
				Usage:     modelUsage(&response.Usage), FinishReason: string(choice.FinishReason),
			}, nil
		}
	}
	return ModelTurn{}, invalidModelResponse()
}

type openAIStreamCall struct {
	id, name, arguments strings.Builder
}

// ModelDelta 是一次上游 chunk 中的正文与推理增量。
type ModelDelta struct {
	Content   string
	Reasoning string
}

func (client *modelClient) stream(ctx context.Context, messages []ModelMessage, tools []ModelTool, onDelta func(ModelDelta) error) (ModelTurn, error) {
	ctx, cancel := context.WithTimeout(ctx, client.config.Timeout)
	defer cancel()
	request := client.request(messages, tools)
	request.StreamOptions = &openai.StreamOptions{IncludeUsage: true}
	stream, err := client.client.CreateChatCompletionStream(ctx, request)
	if err != nil {
		return ModelTurn{}, normalizeModelError(err, client.config.APIKey)
	}
	defer stream.Close()

	result := ModelTurn{Message: ModelMessage{Role: "assistant"}}
	var content strings.Builder
	var reasoning strings.Builder
	var totalBytes int
	parts := make(map[int]*openAIStreamCall)
	for {
		chunk, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return ModelTurn{}, normalizeModelError(err, client.config.APIKey)
		}
		if chunk.Usage != nil {
			result.Usage = modelUsage(chunk.Usage)
		}
		for _, choice := range chunk.Choices {
			if choice.Index != 0 {
				continue
			}
			delta := choice.Delta
			if result.FinishReason != "" && (delta.Content != "" || len(delta.ToolCalls) != 0) {
				return ModelTurn{}, invalidModelResponse()
			}
			totalBytes += len(delta.Content) + len(delta.ReasoningContent)
			if totalBytes > maxModelStreamBytes {
				return ModelTurn{}, invalidModelResponse()
			}
			if delta.Content != "" || delta.ReasoningContent != "" {
				content.WriteString(delta.Content)
				reasoning.WriteString(delta.ReasoningContent)
				if onDelta != nil {
					if err := onDelta(ModelDelta{Content: delta.Content, Reasoning: delta.ReasoningContent}); err != nil {
						return ModelTurn{}, err
					}
				}
			}
			for _, fragment := range delta.ToolCalls {
				index := 0
				if fragment.Index != nil {
					index = *fragment.Index
				} else if len(delta.ToolCalls) > 1 {
					return ModelTurn{}, invalidModelResponse()
				}
				if index < 0 || index >= maxModelToolParts {
					return ModelTurn{}, invalidModelResponse()
				}
				totalBytes += len(fragment.ID) + len(fragment.Function.Name) + len(fragment.Function.Arguments)
				if totalBytes > maxModelStreamBytes {
					return ModelTurn{}, invalidModelResponse()
				}
				part := parts[index]
				if part == nil {
					part = &openAIStreamCall{}
					parts[index] = part
				}
				if fragment.Type != "" && fragment.Type != openai.ToolTypeFunction {
					return ModelTurn{}, invalidModelResponse()
				}
				part.id.WriteString(fragment.ID)
				part.name.WriteString(fragment.Function.Name)
				part.arguments.WriteString(fragment.Function.Arguments)
			}
			if choice.FinishReason != "" {
				result.FinishReason = string(choice.FinishReason)
			}
		}
	}
	if (len(parts) == 0 && result.FinishReason != "stop") || (len(parts) > 0 && result.FinishReason != "tool_calls") {
		return ModelTurn{}, invalidModelResponse()
	}
	indexes := make([]int, 0, len(parts))
	for index := range parts {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	ids := make(map[string]bool, len(parts))
	for _, index := range indexes {
		part := parts[index]
		id, name := part.id.String(), part.name.String()
		if id == "" || name == "" || ids[id] {
			return ModelTurn{}, invalidModelResponse()
		}
		ids[id] = true
		result.Message.Calls = append(result.Message.Calls, ModelCall{ID: id, Name: name, Arguments: part.arguments.String()})
	}
	result.Message.Content = content.String()
	result.Reasoning = reasoning.String()
	return result, nil
}

func modelUsage(usage *openai.Usage) *ModelUsage {
	if usage == nil || (usage.TotalTokens == 0 && usage.PromptTokens == 0 && usage.CompletionTokens == 0) {
		return nil
	}
	return &ModelUsage{PromptTokens: int64(usage.PromptTokens), CompletionTokens: int64(usage.CompletionTokens)}
}

func invalidModelResponse() error {
	return &chatmodel.CallError{Code: "upstream_error", Message: "模型响应不完整，请稍后重试", Retryable: true}
}
