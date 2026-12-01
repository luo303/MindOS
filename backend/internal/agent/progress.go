package agent

import "context"

// ToolProgress 只带前端配对步骤所需的元数据，不包含工具参数或结果。
type ToolProgress struct {
	Kind   string `json:"kind"`
	Tool   string `json:"tool"`
	CallID string `json:"call_id"`
}

type progressKey struct{}

// WithProgress 绑定请求内的工具进度接收端。
func WithProgress(ctx context.Context, onProgress func(ToolProgress) error) context.Context {
	return context.WithValue(ctx, progressKey{}, onProgress)
}
