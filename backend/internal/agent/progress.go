package agent

import (
	"context"
	"encoding/gob"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
)

// ToolProgress 只带前端配对步骤所需的元数据，不包含工具参数或结果。
type ToolProgress struct {
	Kind   string `json:"kind"`
	Tool   string `json:"tool"`
	CallID string `json:"call_id"`
}

func init() {
	gob.Register(ToolProgress{})
	gob.Register([]Numbered{})
}

type progressKey struct{}
type reportRetrievalKey struct{}

// WithProgress 在本次请求的 Runner 消费端订阅步骤，回调不在工具 goroutine 上执行。
func WithProgress(ctx context.Context, onProgress func(ToolProgress) error) context.Context {
	return context.WithValue(ctx, progressKey{}, onProgress)
}

type progressMiddleware struct {
	adk.BaseChatModelAgentMiddleware
}

// WrapInvokableToolCall 在真正调用工具的边界发送事件。审批和失败仍交给原生 Runner 事件。
func (*progressMiddleware) WrapInvokableToolCall(_ context.Context, next adk.InvokableToolCallEndpoint, info *adk.ToolContext) (adk.InvokableToolCallEndpoint, error) {
	return func(ctx context.Context, args string, opts ...tool.Option) (string, error) {
		send := func(output any) {
			// 展示失败不能改变工具执行或人工审批的语义。
			_ = adk.SendEvent(ctx, &adk.AgentEvent{Output: &adk.AgentOutput{CustomizedOutput: output}})
		}
		_, observe := ctx.Value(progressKey{}).(func(ToolProgress) error)
		if observe {
			send(ToolProgress{Kind: "tool_started", Tool: info.Name, CallID: info.CallID})
		}
		// 检索依据与工具步骤走同一条事件流；工具不直接写 SSE。
		callCtx := context.WithValue(ctx, reportRetrievalKey{}, func(hits []Numbered) { send(hits) })
		result, err := next(callCtx, args, opts...)
		if observe && err == nil {
			send(ToolProgress{Kind: "tool_ended", Tool: info.Name, CallID: info.CallID})
		}
		return result, err
	}, nil
}

func reportRetrieval(ctx context.Context, hits []Numbered, fallback func([]Numbered)) {
	if report, ok := ctx.Value(reportRetrievalKey{}).(func([]Numbered)); ok {
		report(hits)
	} else if fallback != nil {
		fallback(hits)
	}
}
