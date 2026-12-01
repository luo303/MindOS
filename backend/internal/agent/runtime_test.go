package agent

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestNativeRuntimeResumesInToolOrder(t *testing.T) {
	var order []string
	modelTurns := 0
	runtime := &Native{limits: DefaultLimits(), registry: NewRegistry(),
		stream: func(_ context.Context, input []ModelMessage, _ []ModelTool, _ int, emit func(string) error) (ModelTurn, error) {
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
