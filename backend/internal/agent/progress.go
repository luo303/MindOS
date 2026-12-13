package agent

import "context"

// ProgressStats 是思考时间线摘要的实时计数，随时可缺省。
type ProgressStats struct {
	Rounds    int   `json:"rounds"`
	ToolCalls int   `json:"tool_calls"`
	ElapsedMS int64 `json:"elapsed_ms"`
}

// ToolProgress 随 SSE 发送给前端：既有工具开始/结束的配对信息，也承载
// thinking 事件与时间线统计。参数和摘要必须由调用方先做限长与脱敏。
type ToolProgress struct {
	Kind       string         `json:"kind"`
	Tool       string         `json:"tool,omitempty"`
	CallID     string         `json:"call_id,omitempty"`
	Iteration  int            `json:"iteration,omitempty"`
	Source     string         `json:"source,omitempty"`
	Text       string         `json:"text,omitempty"`
	Arguments  string         `json:"arguments,omitempty"`
	Status     string         `json:"status,omitempty"`
	Summary    string         `json:"summary,omitempty"`
	Detail     string         `json:"detail,omitempty"`
	DurationMS int64          `json:"duration_ms,omitempty"`
	Stats      *ProgressStats `json:"stats,omitempty"`
}

type progressKey struct{}

// WithProgress 绑定请求内的工具进度接收端。
func WithProgress(ctx context.Context, onProgress func(ToolProgress) error) context.Context {
	return context.WithValue(ctx, progressKey{}, onProgress)
}

func reportProgress(ctx context.Context, progress ToolProgress) error {
	emit, _ := ctx.Value(progressKey{}).(func(ToolProgress) error)
	if emit == nil {
		return nil
	}
	return emit(progress)
}
