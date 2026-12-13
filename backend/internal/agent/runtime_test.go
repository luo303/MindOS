package agent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/luo303/mindos/backend/internal/chatmodel"
)

func TestNativeRuntimeResumesInToolOrder(t *testing.T) {
	var order []string
	modelTurns := 0
	runtime := &Native{limits: DefaultLimits(), registry: NewRegistry(),
		stream: func(_ context.Context, input []ModelMessage, _ []ModelTool, emit func(string) error) (ModelTurn, error) {
			modelTurns++
			if modelTurns == 1 {
				return ModelTurn{Message: ModelMessage{Role: "assistant", Content: "准备处理。", Calls: []ModelCall{
					{ID: "1", Name: "read", Arguments: `{}`}, {ID: "2", Name: "write", Arguments: `{}`},
					{ID: "3", Name: "read", Arguments: `{}`}, {ID: "4", Name: "write", Arguments: `{}`},
				}}, Usage: &ModelUsage{PromptTokens: 30}}, emit("准备处理。")
			}
			for index, expected := range []string{"1", "2", "3", "4"} {
				if input[len(input)-4+index].ToolCallID != expected {
					t.Fatalf("工具结果没有按调用 ID 回填: %+v", input)
				}
			}
			return ModelTurn{Message: ModelMessage{Role: "assistant", Content: "处理完毕。"}}, emit("处理完毕。")
		},
	}
	runtime.tools = []runtimeTool{
		{definition: ModelTool{Name: "read"}, read: func(context.Context, string) (string, error) {
			order = append(order, "read")
			return "read result", nil
		}},
		{definition: ModelTool{Name: "write"}, propose: func(string) (*Proposal, error) {
			return &Proposal{Arguments: json.RawMessage(`{}`), Summary: "测试写入", Version: 1}, nil
		}, write: func(context.Context, json.RawMessage, int64) (string, error) {
			order = append(order, "write")
			return "write result", nil
		}},
	}
	onDelta := func(string) error { return nil }
	state, result, err := runtime.Run(context.Background(), []HistoryMessage{{Role: "user", Content: "处理待办"}}, Journal{}, onDelta)
	if err != nil || result != nil || state.Cursor != 1 || len(state.Proposals()) != 2 || modelTurns != 1 || !reflect.DeepEqual(order, []string{"read"}) {
		t.Fatalf("应停在第一个写入前: state=%+v result=%+v err=%v order=%v", state, result, err, order)
	}
	state.Steps[1].ApprovalID, state.Steps[3].ApprovalID = 10, 11
	state.Steps[1].Decision, state.Steps[3].Decision = "approve", "reject"
	journal := Journal{Commit: func(ctx context.Context, _ *State, step Step, execute func(context.Context) (ToolResult, error)) error {
		_, err := execute(ctx)
		return err
	}}
	result, err = runtime.Resume(context.Background(), state, journal, onDelta)
	if err != nil || result == nil || modelTurns != 2 || result.ToolCalls != 4 || result.PromptTokens < 30 || !reflect.DeepEqual(order, []string{"read", "write", "read"}) {
		t.Fatalf("恢复结果不符: result=%+v err=%v order=%v", result, err, order)
	}
}

func TestNativeRuntimeSplitsThinkingFromAnswer(t *testing.T) {
	runtime := &Native{limits: DefaultLimits(), registry: NewRegistry()}
	turns := 0
	runtime.stream = func(_ context.Context, _ []ModelMessage, _ []ModelTool, emit func(string) error) (ModelTurn, error) {
		turns++
		if turns == 1 {
			if emit != nil {
				_ = emit("先查资料。")
			}
			return ModelTurn{
				Message: ModelMessage{Role: "assistant", Content: "先查资料。",
					Calls: []ModelCall{{ID: "1", Name: "read", Arguments: `{"query":"x"}`}}},
				Reasoning: "我需要先查知识库。",
			}, nil
		}
		if emit != nil {
			_ = emit("最终回答。")
		}
		return ModelTurn{Message: ModelMessage{Role: "assistant", Content: "最终回答。"}, Reasoning: "信息足够了。"}, nil
	}
	runtime.tools = []runtimeTool{{definition: ModelTool{Name: "read"}, read: func(context.Context, string) (string, error) {
		return `{"ok":true}`, nil
	}, summarize: func(string, ToolResult) (string, string) { return "读取完成", "" }}}

	var events []ToolProgress
	ctx := WithProgress(t.Context(), func(progress ToolProgress) error {
		events = append(events, progress)
		return nil
	})
	state, result, err := runtime.Run(ctx, []HistoryMessage{{Role: "user", Content: "问题"}}, Journal{}, nil)
	if err != nil || result == nil {
		t.Fatalf("run: result=%+v err=%v", result, err)
	}
	if result.Answer != "最终回答。" || state.Answer != "最终回答。" {
		t.Fatalf("answer leaked tool-round content: result=%q state=%q", result.Answer, state.Answer)
	}
	wantSources := []string{TraceSourceReasoning, TraceSourceContent, "", TraceSourceReasoning}
	if len(state.Trace) != len(wantSources) {
		t.Fatalf("trace = %+v", state.Trace)
	}
	for index, want := range wantSources {
		if state.Trace[index].Source != want {
			t.Fatalf("trace[%d] = %+v", index, state.Trace[index])
		}
		if index != 2 && state.Trace[index].Kind != TraceKindThinking {
			t.Fatalf("trace[%d] = %+v", index, state.Trace[index])
		}
	}
	tool := state.Trace[2]
	if tool.Kind != TraceKindTool || tool.Tool != "read" || tool.Status != "ok" || tool.Summary != "读取完成" {
		t.Fatalf("tool trace = %+v", tool)
	}
	if state.Trace[0].Iteration != 1 || state.Trace[1].Iteration != 1 || state.Trace[3].Iteration != 2 {
		t.Fatalf("iterations = %+v", state.Trace)
	}

	var thinking, toolEvents []ToolProgress
	for _, event := range events {
		switch event.Kind {
		case TraceKindThinking:
			thinking = append(thinking, event)
		case "tool_started", "tool_ended":
			toolEvents = append(toolEvents, event)
		}
	}
	if len(thinking) != 3 {
		t.Fatalf("thinking events = %+v", thinking)
	}
	last := thinking[len(thinking)-1]
	if last.Stats == nil || last.Stats.Rounds != 2 || last.Stats.ToolCalls != 1 {
		t.Fatalf("last stats = %+v", last.Stats)
	}
	if len(toolEvents) != 2 || toolEvents[0].Kind != "tool_started" || toolEvents[0].Arguments != `{"query":"x"}` ||
		toolEvents[0].Stats == nil || toolEvents[1].Kind != "tool_ended" || toolEvents[1].Summary != "读取完成" ||
		toolEvents[1].Status != "ok" || toolEvents[1].Stats == nil || toolEvents[1].Stats.ToolCalls != 1 {
		t.Fatalf("tool events = %+v", toolEvents)
	}
}

func TestContextWindowUsesEachRequestAndPreservesTotalUsage(t *testing.T) {
	runtime := &Native{limits: DefaultLimits(), registry: NewRegistry()}
	modelCalls := 0
	runtime.tools = []runtimeTool{{definition: ModelTool{Name: "read"}, read: func(context.Context, string) (string, error) {
		return "result", nil
	}}}
	runtime.stream = func(_ context.Context, _ []ModelMessage, _ []ModelTool, _ func(string) error) (ModelTurn, error) {
		modelCalls++
		message := ModelMessage{Role: "assistant", Content: "answer"}
		if modelCalls == 1 {
			message.Calls = []ModelCall{{ID: "read1", Name: "read", Arguments: "{}"}}
		}
		return ModelTurn{Message: message, Usage: &ModelUsage{PromptTokens: 90000}}, nil
	}
	_, result, err := runtime.Run(t.Context(), []HistoryMessage{{Role: "user", Content: "question"}}, Journal{}, nil)
	if err != nil || modelCalls != 2 || result == nil || result.PromptTokens != 180000 {
		t.Fatalf("calls = %d, result = %+v, error = %v", modelCalls, result, err)
	}
}

func TestContextWindowCountsToolDefinitionsBeforeSending(t *testing.T) {
	runtime := &Native{limits: DefaultLimits(), registry: NewRegistry()}
	runtime.tools = []runtimeTool{{definition: ModelTool{Name: "read", Description: strings.Repeat("x", 360000)}}}
	runtime.stream = func(context.Context, []ModelMessage, []ModelTool, func(string) error) (ModelTurn, error) {
		t.Fatal("oversized request reached model")
		return ModelTurn{}, nil
	}
	_, _, err := runtime.Run(t.Context(), []HistoryMessage{{Role: "user", Content: "question"}}, Journal{}, nil)
	if !errors.Is(err, ErrContextWindowExceeded) {
		t.Fatalf("error = %v", err)
	}
}

func TestModelContextWindowOverridesDeploymentDefault(t *testing.T) {
	modelWindow := 64000
	runner, ok := NewBuilder(nil, nil, nil, DefaultLimits(), 8).
		Build(&chatmodel.Resolved{Model: "fixture", ContextWindow: &modelWindow}, RunMeta{}, NewRegistry(), "", nil).(*Native)
	if !ok || runner.limits.ContextWindow != 64000 || runner.limits.OutputReserve != 4096 || runner.limits.ContextMargin != 3200 {
		t.Fatalf("model-specific window limits = %+v", runner.limits)
	}
}
