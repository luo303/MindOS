package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/luo303/mindos/backend/internal/agent"
)

func traceHasThinking(payload *TracePayload, text string) bool {
	if payload == nil {
		return false
	}
	for _, item := range payload.Items {
		if item.Kind == agent.TraceKindThinking && item.Text == text {
			return true
		}
	}
	return false
}

// 普通直答没有过程项：不收尾空区块，done 里也不出现 trace 字段。
func TestTraceFromStateWithoutItems(t *testing.T) {
	if payload := traceFromState(nil); payload != nil {
		t.Fatalf("nil state payload = %+v", payload)
	}
	if payload := traceFromState(&agent.State{Iterations: 2, ToolCalls: 1}); payload != nil {
		t.Fatalf("empty trace payload = %+v", payload)
	}
	if value := traceJSON(&agent.State{Iterations: 2}); value != nil {
		t.Fatalf("empty trace JSON = %s", value)
	}
}

func TestTraceFromStateCopiesItems(t *testing.T) {
	state := traceStateFixture()
	payload := traceFromState(state)
	if payload == nil || payload.Rounds != 2 || payload.ToolCalls != 1 || payload.ElapsedMS != 1500 || len(payload.Items) != 2 {
		t.Fatalf("payload = %+v", payload)
	}
	// 收尾快照不随后续状态修改而变化。
	state.Trace[0].Text = "改掉"
	if payload.Items[0].Text != "先查待办" {
		t.Fatalf("payload shares state slice: %+v", payload.Items[0])
	}
}

func TestTraceJSONRoundTrip(t *testing.T) {
	value := traceJSON(traceStateFixture())
	if value == nil {
		t.Fatal("expected trace JSON")
	}
	var payload TracePayload
	if err := json.Unmarshal(value, &payload); err != nil {
		t.Fatalf("unmarshal trace: %v", err)
	}
	if payload.Rounds != 2 || payload.ToolCalls != 1 || payload.ElapsedMS != 1500 {
		t.Fatalf("payload = %+v", payload)
	}
	if len(payload.Items) != 2 || payload.Items[1].Kind != agent.TraceKindTool || payload.Items[1].Summary != "没有待办" {
		t.Fatalf("items = %+v", payload.Items)
	}
	if !strings.Contains(string(value), `"elapsed_ms":1500`) {
		t.Fatalf("trace JSON not snake_case: %s", value)
	}
}
