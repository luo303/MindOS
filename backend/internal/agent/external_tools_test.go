package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/luo303/mindos/backend/internal/chatmodel"
)

func TestSelectedExternalReadUsesOnlyToolArguments(t *testing.T) {
	target := ExternalTarget{ConnectionID: 6, ToolID: 11, Name: "lookup", ConnectionName: "库"}
	tool := ExternalTool{Target: target, Schema: json.RawMessage(`{"type":"object"}`), Policy: ExternalTrustedRead}
	var called int
	builder := NewBuilder(nil, nil, nil, DefaultLimits(), 1).WithExternalTools(func(_ context.Context, owner int64, selected ExternalTarget, args json.RawMessage) (ExternalCall, func(), error) {
		if owner != 3 || selected != target || string(args) != `{"query":"note"}` {
			t.Fatalf("unexpected call: owner=%d, target=%+v, args=%s", owner, selected, args)
		}
		return func(context.Context) ToolResult {
			called++
			return ToolResult{Content: "外部查询结果", Outcome: "ok"}
		}, func() {}, nil
	})
	model := &chatmodel.Resolved{ID: 1, BaseURL: "https://example.com", Model: "fixture"}
	runner := builder.Build(model, RunMeta{OwnerID: 3, ConversationID: 5, ExternalTools: []ExternalTool{tool}}, NewRegistry(), "", nil).(*Native)
	var turns int
	runner.stream = func(_ context.Context, messages []ModelMessage, tools []ModelTool, _ func(ModelDelta) error) (ModelTurn, error) {
		turns++
		if len(tools) != 1 || tools[0].Name != "mcp_6_11" {
			t.Fatalf("tool definitions: %+v", tools)
		}
		if turns == 1 {
			return ModelTurn{Message: ModelMessage{Role: "assistant", Calls: []ModelCall{{ID: "read", Name: tools[0].Name, Arguments: `{"query":"note"}`}}}}, nil
		}
		if last := messages[len(messages)-1]; last.ToolCallID != "read" || last.Content != "外部查询结果" {
			t.Fatalf("wrong tool result: %+v", last)
		}
		return ModelTurn{Message: ModelMessage{Role: "assistant", Content: "完成"}}, nil
	}
	state, result, err := runner.Run(t.Context(), []HistoryMessage{{Role: "user", Content: "private context"}}, Journal{}, func(string) error { return nil })
	if err != nil || result == nil || state.Version != 2 || len(state.ExternalTools) != 1 || called != 1 {
		t.Fatalf("run: state=%+v, result=%+v, calls=%d, error=%v", state, result, called, err)
	}
	single := builder.Build(model, RunMeta{OwnerID: 3, ExternalTools: []ExternalTool{tool}}, NewRegistry(), "", nil).(*Native)
	if len(single.tools) != 0 {
		t.Fatalf("/ask unexpectedly registered external tools")
	}
}

func TestTrustedAllExternalToolExecutesWithoutApproval(t *testing.T) {
	target := ExternalTarget{ConnectionID: 6, ToolID: 11, Name: "write", ConnectionName: "库"}
	tool := ExternalTool{Target: target, Schema: json.RawMessage(`{"type":"object"}`), Policy: ExternalTrustedAll}
	var called int
	builder := NewBuilder(nil, nil, nil, DefaultLimits(), 1).WithExternalTools(func(_ context.Context, owner int64, selected ExternalTarget, args json.RawMessage) (ExternalCall, func(), error) {
		if owner != 3 || selected != target || string(args) != `{"item":"one"}` {
			t.Fatalf("unexpected call: owner=%d, target=%+v, args=%s", owner, selected, args)
		}
		return func(context.Context) ToolResult {
			called++
			return ToolResult{Content: "外部写入结果", Outcome: "ok"}
		}, func() {}, nil
	})
	model := &chatmodel.Resolved{ID: 1, BaseURL: "https://example.com", Model: "fixture"}
	runner := builder.Build(model, RunMeta{OwnerID: 3, ConversationID: 5, ExternalTools: []ExternalTool{tool}}, NewRegistry(), "", nil).(*Native)
	var turns int
	runner.stream = func(_ context.Context, messages []ModelMessage, tools []ModelTool, _ func(ModelDelta) error) (ModelTurn, error) {
		turns++
		if len(tools) != 1 || tools[0].Name != target.ModelName() {
			t.Fatalf("tool definitions: %+v", tools)
		}
		if turns == 1 {
			return ModelTurn{Message: ModelMessage{Role: "assistant", Calls: []ModelCall{{ID: "write", Name: tools[0].Name, Arguments: `{"item":"one"}`}}}}, nil
		}
		if last := messages[len(messages)-1]; last.ToolCallID != "write" || last.Content != "外部写入结果" {
			t.Fatalf("wrong tool result: %+v", last)
		}
		return ModelTurn{Message: ModelMessage{Role: "assistant", Content: "完成"}}, nil
	}
	state, result, err := runner.Run(t.Context(), []HistoryMessage{{Role: "user", Content: "执行"}}, Journal{}, func(string) error { return nil })
	if err != nil || result == nil || called != 1 || len(state.Proposals()) != 0 {
		t.Fatalf("run: state=%+v, result=%+v, calls=%d, error=%v", state, result, called, err)
	}
}

func TestResumeDropsRevokedExternalResultButKeepsCallPair(t *testing.T) {
	target := ExternalTarget{ConnectionID: 8, ToolID: 2, Name: "lookup"}
	runner := &Native{registry: NewRegistry(), modelIdentity: "test"}
	state := &State{Version: 2, ModelIdentity: "test", Messages: []ModelMessage{
		{Role: "system", Content: "old"},
		{Role: "assistant", Calls: []ModelCall{{ID: "remote", Name: target.ModelName(), Arguments: `{"sensitive":"value"}`}}},
		{Role: "tool", ToolCallID: "remote", Content: "private result from revoked connection"},
	}}
	if err := runner.refreshContext(t.Context(), state); err != nil {
		t.Fatal(err)
	}
	if len(state.Messages) != 3 || state.Messages[2].ToolCallID != "remote" ||
		state.Messages[2].Content == "private result from revoked connection" || state.Messages[1].Calls[0].Arguments != "{}" {
		t.Fatalf("revoked call not sanitized: %+v", state.Messages)
	}
}

func TestExternalWritePausesWithoutPreflight(t *testing.T) {
	target := ExternalTarget{ConnectionID: 1, ToolID: 2, Name: "create", Policy: ExternalApprovalRequired}
	tool := ExternalTool{Target: target, Schema: json.RawMessage(`{"type":"object"}`), Policy: ExternalApprovalRequired}
	builder := NewBuilder(nil, nil, nil, DefaultLimits(), 1).WithExternalTools(
		func(context.Context, int64, ExternalTarget, json.RawMessage) (ExternalCall, func(), error) {
			t.Fatal("prepared remote write before approval")
			return nil, nil, nil
		},
	).WithExternalWriteValidation(func(_ json.RawMessage, args json.RawMessage) (json.RawMessage, error) { return args, nil })
	model := &chatmodel.Resolved{ID: 1, BaseURL: "https://example.com", Model: "fixture"}
	runner := builder.Build(model, RunMeta{OwnerID: 1, ConversationID: 2, CheckpointID: "write", ExternalTools: []ExternalTool{tool}},
		NewRegistry(), "", nil).(*Native)
	runner.stream = func(_ context.Context, _ []ModelMessage, tools []ModelTool, _ func(ModelDelta) error) (ModelTurn, error) {
		if len(tools) != 1 || tools[0].Name != target.ModelName() {
			t.Fatalf("missing external tool: %+v", tools)
		}
		return ModelTurn{Message: ModelMessage{Role: "assistant", Calls: []ModelCall{{ID: "write", Name: tools[0].Name, Arguments: `{"item":"one"}`}}}}, nil
	}
	state, result, err := runner.Run(t.Context(), []HistoryMessage{{Role: "user", Content: "create item"}}, Journal{}, func(string) error { return nil })
	if err != nil || result != nil || state.Cursor != 0 || len(state.Proposals()) != 1 || state.Proposals()[0].Proposal.Target == nil {
		t.Fatalf("expected pending proposal: state=%+v result=%+v err=%v", state, result, err)
	}
}
