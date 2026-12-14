package agent

import (
	"context"
	"encoding/json"
	"strings"
)

// 时间线与事件载荷的硬上限：超限截断而不是报错，保证断点和 SSE 有界。
const (
	TraceKindThinking = "thinking"
	TraceKindTool     = "tool"

	TraceSourceContent   = "content"
	TraceSourceReasoning = "reasoning"

	maxTraceItems     = 200
	maxThinkingChars  = 4000
	maxToolTextChars  = 1000
	maxTraceJSONBytes = 64 << 10
)

// TraceItem 是本轮思考时间线上的一项：思考段落或一次工具调用。
type TraceItem struct {
	Kind       string `json:"kind"`
	Iteration  int    `json:"iteration,omitempty"`
	Source     string `json:"source,omitempty"`
	Text       string `json:"text,omitempty"`
	Tool       string `json:"tool,omitempty"`
	CallID     string `json:"call_id,omitempty"`
	Arguments  string `json:"arguments,omitempty"`
	Status     string `json:"status,omitempty"`
	Summary    string `json:"summary,omitempty"`
	Detail     string `json:"detail,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

// recordThinking 把一段过程说明写入时间线并实时通知前端。
// 空文本（例如只有工具调用的轮次）不产生条目。
func (state *State) recordThinking(ctx context.Context, source, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	item := state.addTrace(TraceItem{Kind: TraceKindThinking, Iteration: state.Iterations, Source: source, Text: text})
	return reportProgress(ctx, ToolProgress{
		Kind: TraceKindThinking, Iteration: item.Iteration, Source: source, Text: item.Text, Stats: state.progressStats(),
	})
}

func (state *State) progressStats() *ProgressStats {
	return &ProgressStats{Rounds: state.Iterations, ToolCalls: state.ToolCalls, ElapsedMS: state.ElapsedMS}
}

// addTrace 追加一项并按上限裁剪：先限单项文本长度；条目数超限时优先丢弃
// 较早的 thinking，仍不够再丢弃最早的工具步骤。
func (state *State) addTrace(item TraceItem) TraceItem {
	switch item.Kind {
	case TraceKindThinking:
		item.Text = truncateTraceText(item.Text, maxThinkingChars)
	case TraceKindTool:
		item.Arguments = truncateTraceText(item.Arguments, maxToolTextChars)
		item.Summary = truncateTraceText(item.Summary, maxToolTextChars)
		item.Detail = truncateTraceText(item.Detail, maxToolTextChars)
	}
	if len(state.Trace) >= maxTraceItems {
		state.Trace = dropOldestTrace(state.Trace)
	}
	state.Trace = append(state.Trace, item)
	// 序列化后仍可能超过 64 KiB（例如 200 条较长的工具步骤）：
	// 继续丢条目，直到断点与落库的 trace 都有界。
	for len(state.Trace) > 0 {
		encoded, err := json.Marshal(state.Trace)
		if err != nil || len(encoded) <= maxTraceJSONBytes {
			break
		}
		state.Trace = dropOldestTrace(state.Trace)
	}
	return item
}

// dropOldestTrace 优先丢弃较早的 thinking，仍没有时丢弃最早的整体条目。
func dropOldestTrace(items []TraceItem) []TraceItem {
	drop := 0
	for index, existing := range items {
		if existing.Kind == TraceKindThinking {
			drop = index
			break
		}
	}
	return append(items[:drop], items[drop+1:]...)
}

// truncateTraceText 按字符（而不是字节）截断，避免切断多字节文本。
func truncateTraceText(value string, limit int) string {
	if value == "" || limit <= 0 {
		return value
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	if limit == 1 {
		return string(runes[:1])
	}
	return string(runes[:limit-1]) + "…"
}
