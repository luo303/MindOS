package agent

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"
)

// 时间线与事件载荷的硬上限：超限截断而不是报错，保证断点和 SSE 有界。
const (
	TraceKindThinking      = "thinking"
	TraceKindThinkingDelta = "thinking_delta" // 仅用于 SSE，不写入快照
	TraceKindTool          = "tool"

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

// addThinking 忽略空段落，并沿用时间线的长度与容量限制。
func (state *State) addThinking(source, text string) (TraceItem, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return TraceItem{}, false
	}
	return state.addTrace(TraceItem{Kind: TraceKindThinking, Iteration: state.Iterations, Source: source, Text: text}), true
}

// recordThinking 写入最终段落，并发送兼容旧客户端的整段事件。
func (state *State) recordThinking(ctx context.Context, source, text string) error {
	item, ok := state.addThinking(source, text)
	if !ok {
		return nil
	}
	return reportProgress(ctx, ToolProgress{
		Kind: TraceKindThinking, Iteration: item.Iteration, Source: source, Text: item.Text, Stats: state.progressStats(),
	})
}

// reasoningPreview 只在一次模型调用内存在；模型断流时可用已发送的前缀收尾。
type reasoningPreview struct {
	text  strings.Builder
	chars int
}

func (preview *reasoningPreview) report(ctx context.Context, state *State, text string) error {
	remaining := maxThinkingChars - preview.chars
	if text == "" || remaining <= 0 {
		return nil
	}
	if preview.chars == 0 {
		text = strings.TrimLeftFunc(text, unicode.IsSpace)
		if text == "" {
			return nil
		}
	}
	// 只忽略段首空白。按字符计数、按字节边界截断，保留段内的空格和换行。
	count := 0
	for offset := range text {
		if count == remaining {
			text = text[:offset]
			break
		}
		count++
	}
	if err := reportProgress(ctx, ToolProgress{
		Kind: TraceKindThinkingDelta, Iteration: state.Iterations, Source: TraceSourceReasoning,
		Text: text, Stats: state.progressStats(),
	}); err != nil {
		return err
	}
	preview.text.WriteString(text)
	preview.chars += count
	return nil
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
