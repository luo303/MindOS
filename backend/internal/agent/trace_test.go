package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTraceTruncatesThinkingToCharacterLimit(t *testing.T) {
	var state State
	item := state.addTrace(TraceItem{Kind: TraceKindThinking, Text: strings.Repeat("思", maxThinkingChars+50)})
	if got := utf8.RuneCountInString(item.Text); got != maxThinkingChars {
		t.Fatalf("thinking runes = %d, want %d", got, maxThinkingChars)
	}
	if !strings.HasSuffix(item.Text, "…") {
		t.Fatalf("truncated text should end with ellipsis: %q", item.Text[len(item.Text)-3:])
	}
}

func TestTraceTruncatesToolFieldsAndPrefersDroppingThinking(t *testing.T) {
	var state State
	item := state.addTrace(TraceItem{Kind: TraceKindTool, Arguments: strings.Repeat("a", maxToolTextChars+10),
		Summary: strings.Repeat("摘", maxToolTextChars+10), Detail: strings.Repeat("d", maxToolTextChars+10)})
	if utf8.RuneCountInString(item.Arguments) != maxToolTextChars ||
		utf8.RuneCountInString(item.Summary) != maxToolTextChars ||
		utf8.RuneCountInString(item.Detail) != maxToolTextChars {
		t.Fatalf("tool fields not capped: %d/%d/%d", utf8.RuneCountInString(item.Arguments),
			utf8.RuneCountInString(item.Summary), utf8.RuneCountInString(item.Detail))
	}

	var capped State
	capped.addTrace(TraceItem{Kind: TraceKindThinking, Text: "最早的过程说明"})
	for index := 0; index < maxTraceItems; index++ {
		capped.addTrace(TraceItem{Kind: TraceKindTool, Tool: "read"})
	}
	if len(capped.Trace) != maxTraceItems {
		t.Fatalf("items = %d, want %d", len(capped.Trace), maxTraceItems)
	}
	for _, existing := range capped.Trace {
		if existing.Kind == TraceKindThinking {
			t.Fatalf("oldest thinking should be dropped first: %+v", existing)
		}
	}

	var bytesCapped State
	for index := 0; index < maxTraceItems; index++ {
		bytesCapped.addTrace(TraceItem{Kind: TraceKindTool, Tool: "read",
			Summary: strings.Repeat("摘", maxToolTextChars), Detail: strings.Repeat("细", maxToolTextChars)})
	}
	encoded, err := json.Marshal(bytesCapped.Trace)
	if err != nil {
		t.Fatalf("marshal trace: %v", err)
	}
	if len(encoded) > maxTraceJSONBytes {
		t.Fatalf("trace bytes = %d, want <= %d", len(encoded), maxTraceJSONBytes)
	}
	if len(bytesCapped.Trace) == 0 || len(bytesCapped.Trace) >= maxTraceItems {
		t.Fatalf("trace items = %d, want trimmed but non-empty", len(bytesCapped.Trace))
	}
}
