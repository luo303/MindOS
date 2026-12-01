package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/luo303/mindos/backend/internal/chatmodel"
)

func TestResumeRechecksContextAndPreservesCitationNumbers(t *testing.T) {
	state := &State{Version: 1, Iterations: 1, ModelIdentity: "original", Hits: []Numbered{
		{N: 1, Hit: Hit{ChunkID: 11}}, {N: 2, Hit: Hit{ChunkID: 22}},
	}, Messages: []ModelMessage{
		{Role: "system", Content: "old instructions"},
		{Role: "system", Content: "old defaults", MemoryDefaults: true},
		{Role: "user", Content: "测试"},
		{Role: "assistant", Calls: []ModelCall{{ID: "k", Name: "search_knowledge"}, {ID: "m", Name: "search_memory"}}},
		{Role: "tool", ToolCallID: "k", Content: `[{"n":1,"content":"deleted"},{"n":2,"content":"visible"}]`},
		{Role: "tool", ToolCallID: "m", Content: `[{"id":8,"version":1,"text":"superseded"},{"id":9,"version":2,"text":"current"}]`},
	}}
	runner := &Native{registry: NewRegistry(), limits: DefaultLimits(), modelIdentity: "original", instruction: "new instructions",
		visibleChunks:   func(context.Context, []int64) ([]int64, error) { return []int64{22}, nil },
		visibleMemories: func(context.Context, []int64) (map[int64]int, error) { return map[int64]int{8: 2, 9: 2}, nil },
	}
	runner.stream = func(_ context.Context, messages []ModelMessage, _ []ModelTool, _ int, _ func(string) error) (ModelTurn, error) {
		if len(messages) != 5 || messages[0].Content != "new instructions" || messages[3].ToolCallID != "k" || messages[4].ToolCallID != "m" ||
			strings.Contains(messages[3].Content, "deleted") || !strings.Contains(messages[3].Content, "visible") ||
			strings.Contains(messages[4].Content, "superseded") || !strings.Contains(messages[4].Content, "current") {
			t.Fatalf("stale or misaligned context: %+v", messages)
		}
		if _, found := runner.registry.Get(1); found || runner.registry.Register([]Hit{{ChunkID: 33}})[0].N != 3 {
			t.Fatal("an invalidated citation number was recycled")
		}
		return ModelTurn{Message: ModelMessage{Role: "assistant", Content: "回答"}}, nil
	}
	if _, err := runner.Resume(t.Context(), state, Journal{}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestResumeRejectsChangedModelBeforeExecutingAnyStep(t *testing.T) {
	runner := &Native{modelIdentity: "new"}
	_, err := runner.Resume(t.Context(), &State{Version: 1, ModelIdentity: "old", Iterations: 1,
		Messages: []ModelMessage{{Role: "system"}, {Role: "user"}},
	}, Journal{}, nil)
	var callErr *chatmodel.CallError
	if !errors.As(err, &callErr) || callErr.Code != "approval_model_changed" {
		t.Fatalf("unexpected result: %v", err)
	}
}
