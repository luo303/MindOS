package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/approval"
	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/testsupport"
	"github.com/luo303/mindos/backend/internal/todo"
)

func TestNativeApprovalBatchMultiPauseAndReplay(t *testing.T) {
	conversations, db, owner := newConversationDB(t)
	ctx := context.Background()
	conversation := &Conversation{OwnerID: owner, Title: "批量对话"}
	if err := conversations.Create(ctx, conversation); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct{ Messages []agent.ModelMessage }
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		switch calls.Add(1) {
		case 1:
			sendTestTurn(t, writer, "先处理。", []agent.ModelCall{
				{ID: "c1", Name: "create_todo", Arguments: `{"title":"第一项"}`},
				{ID: "r1", Name: "list_todos", Arguments: `{}`},
				{ID: "c2", Name: "create_todo", Arguments: `{"title":"第二项"}`},
			})
		case 2:
			if len(payload.Messages) < 3 || !strings.Contains(payload.Messages[len(payload.Messages)-2].Content, `第一项`) ||
				!strings.Contains(payload.Messages[len(payload.Messages)-1].Content, `拒绝`) {
				t.Errorf("expected read after first write and rejection, got %+v", payload.Messages)
			}
			sendTestTurn(t, writer, "还有一项。", []agent.ModelCall{{ID: "c3", Name: "create_todo", Arguments: `{"title":"第三项"}`}})
		case 3:
			sendTestTurn(t, writer, "处理完成。", nil)
		default:
			t.Error("repeat request must not call model")
		}
	}))
	defer model.Close()
	approvals := approval.NewService(approval.NewRepository(db))
	todos := todo.NewService(todo.NewRepository(db))
	models := &fakeResolver{resolved: &chatmodel.Resolved{ID: 4, BaseURL: model.URL, Model: "stub", APIKey: "fixture-key"}}
	builder := agent.NewBuilder(nil, nil, todos, agent.DefaultLimits(), 8)
	newService := func() *Service {
		return NewService(models, NewRepository(db), builder, conversations, nil, approvals, nil)
	}
	service := newService()
	initial := &fakeEmitter{}
	if err := service.AskInConversation(ctx, owner, conversation.ID, AskInput{Question: "请处理这些待办"}, initial); err != nil {
		t.Fatal(err)
	}
	if !initial.done.AwaitingApproval || initial.done.ApprovalBatchID <= 0 || initial.deltas.String() != "先处理。" || calls.Load() != 1 {
		t.Fatalf("initial pause: %+v, deltas=%q errors=%v", initial.done, initial.deltas.String(), initial.errors)
	}
	if initial.done.Trace == nil || initial.done.Trace.Rounds != 1 || initial.done.Trace.ToolCalls == 0 ||
		!traceHasThinking(initial.done.Trace, "先处理。") {
		t.Fatalf("initial trace: %+v", initial.done.Trace)
	}
	members, err := service.ListApprovals(ctx, owner, conversation.ID, "all")
	// 工具调用前的正文属于思考过程，不再计入最终回答或 partial_answer。
	if err != nil || len(members) != 2 || members[0].BatchSize != 2 || members[0].BatchStatus != "pending" || members[0].PartialAnswer != "" {
		t.Fatalf("batch projection: %+v, err=%v", members, err)
	}
	decisions := []BatchDecision{{ApprovalID: members[1].ID, Decision: "reject"}, {ApprovalID: members[0].ID, Decision: "approve"}}
	if err := service.DecideApprovalBatch(ctx, owner, initial.done.ApprovalBatchID, decisions[:1], &fakeEmitter{}); !errors.Is(err, errInvalidDecisions) {
		t.Fatalf("partial decisions: %v", err)
	}
	if err := service.DecideApprovalBatch(ctx, owner, initial.done.ApprovalBatchID, []BatchDecision{decisions[0], decisions[0]}, &fakeEmitter{}); !errors.Is(err, errInvalidDecisions) {
		t.Fatalf("duplicated decisions: %v", err)
	}
	other := testsupport.NewUser(t, db, "other-batch@example.com")
	if err := service.DecideApprovalBatch(ctx, other, initial.done.ApprovalBatchID, decisions, &fakeEmitter{}); !errors.Is(err, approval.ErrNotFound) {
		t.Fatalf("cross tenant batch decision: %v", err)
	}
	if items, err := todos.List(ctx, owner, todo.Filter{}); err != nil || len(items) != 0 || calls.Load() != 1 {
		t.Fatalf("writes before claim: %+v err=%v", items, err)
	}
	if err := service.AskInConversation(ctx, owner, conversation.ID, AskInput{Question: "另起一轮"}, &fakeEmitter{}); !errors.Is(err, ErrApprovalPending) {
		t.Fatalf("ask during pause: %v", err)
	}
	// 模拟第一项已提交后进程退出。剩余工具仍从数据库快照而不是旧实例恢复。
	row, state, _, err := service.batches.claim(ctx, owner, initial.done.ApprovalBatchID, decisions)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := service.batches.claim(ctx, owner, row.ID, decisions); !errors.Is(err, errBatchBusy) {
		t.Fatalf("active lease not exclusive: %v", err)
	}
	if err := service.batches.journal(row.meta(), row).Commit(ctx, state, state.Steps[0], func(ctx context.Context) (agent.ToolResult, error) {
		first := state.Steps[0]
		_, err := todos.Create(ctx, owner, todo.CreateInput{Title: "第一项", Source: todo.SourceAI, ApprovalID: &first.ApprovalID})
		if err == nil {
			state.Messages = append(state.Messages, agent.ModelMessage{Role: "tool", ToolCallID: "c1", Content: "已创建待办：第一项"})
			state.Cursor++
		}
		return agent.ToolResult{Outcome: "ok"}, err
	}); err != nil {
		t.Fatal(err)
	}
	if err := batchQuery(db, owner, conversation.ID, row.ID).Update("lease_until", time.Now().UTC().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	service = newService()
	if err := service.AskInConversation(ctx, owner, conversation.ID, AskInput{Question: "租约过期后另起一轮"}, &fakeEmitter{}); !errors.Is(err, ErrApprovalPending) {
		t.Fatalf("new chat bypassed a retryable batch: %v", err)
	}
	second := &fakeEmitter{}
	if err := service.DecideApprovalBatch(ctx, owner, row.ID, decisions, second); err != nil {
		t.Fatal(err)
	}
	if !second.done.AwaitingApproval || second.done.ApprovalBatchID == row.ID || second.deltas.String() != "还有一项。" {
		t.Fatalf("second pause: %+v deltas=%q errors=%v", second.done, second.deltas.String(), second.errors)
	}
	// 暂停-恢复期间 trace 必须连续：前一段思考保留，后一段追加在后面。
	trace := second.done.Trace
	if trace == nil || trace.Rounds != 2 || len(trace.Items) <= len(initial.done.Trace.Items) ||
		trace.Items[0] != initial.done.Trace.Items[0] || !traceHasThinking(trace, "还有一项。") {
		t.Fatalf("trace did not carry across pause: initial=%+v second=%+v", initial.done.Trace, trace)
	}
	toolSeen := false
	for _, item := range trace.Items {
		if item.Kind == agent.TraceKindTool && item.Tool == "list_todos" && item.Status == "ok" && item.Summary != "" {
			toolSeen = true
		}
	}
	if !toolSeen {
		t.Fatalf("resumed read tool missing from trace: %+v", trace.Items)
	}
	items, err := service.ListApprovals(ctx, owner, conversation.ID, "all")
	if err != nil || len(items) != 3 || items[0].PartialAnswer != "" {
		t.Fatalf("second batch: %+v err=%v", items, err)
	}
	emitter := &fakeEmitter{}
	if err := service.DecideApprovalBatch(ctx, owner, row.ID, decisions, emitter); err != nil || emitter.done.ApprovalBatchID != second.done.ApprovalBatchID || calls.Load() != 2 {
		t.Fatalf("replay paused response: %+v err=%v", emitter.done, err)
	}
	lastDecision := []BatchDecision{{ApprovalID: items[0].ID, Decision: "approve"}}
	final := &fakeEmitter{}
	if err := service.DecideApprovalBatch(ctx, owner, second.done.ApprovalBatchID, lastDecision, final); err != nil || final.done.AssistantMessageID == 0 || final.deltas.String() != "处理完成。" {
		t.Fatalf("finish: %+v err=%v", final.done, err)
	}
	same := &fakeEmitter{}
	if err := service.DecideApprovalBatch(ctx, owner, second.done.ApprovalBatchID, lastDecision, same); err != nil ||
		string(marshalJSON(same.done)) != string(marshalJSON(final.done)) || calls.Load() != 3 {
		t.Fatalf("terminal replay: %+v err=%v", same.done, err)
	}
	if final.done.Trace == nil || final.done.Trace.Rounds != 3 || !traceHasThinking(final.done.Trace, "还有一项。") {
		t.Fatalf("final trace: %+v", final.done.Trace)
	}
	messages, err := conversations.ListMessages(ctx, owner, conversation.ID, 10, 0)
	if err != nil || len(messages) != 2 || messages[1].Content != "处理完成。" {
		t.Fatalf("one final assistant message expected: %+v err=%v", messages, err)
	}
	if messages[1].Trace == nil {
		t.Fatal("assistant message lost its trace")
	}
	var persisted TracePayload
	if err := json.Unmarshal(messages[1].Trace, &persisted); err != nil {
		t.Fatalf("persisted trace: %v", err)
	}
	if string(marshalJSON(persisted)) != string(marshalJSON(*final.done.Trace)) {
		t.Fatalf("persisted trace differs from done: %+v vs %+v", persisted, *final.done.Trace)
	}
	if created, err := todos.List(ctx, owner, todo.Filter{}); err != nil || len(created) != 2 {
		t.Fatalf("approved writes must run exactly once: %+v err=%v", created, err)
	}
}

func sendTestTurn(t *testing.T, writer http.ResponseWriter, content string, calls []agent.ModelCall) {
	t.Helper()
	toolCalls := make([]any, 0, len(calls))
	for index, call := range calls {
		toolCalls = append(toolCalls, map[string]any{"index": index, "id": call.ID, "type": "function",
			"function": map[string]string{"name": call.Name, "arguments": call.Arguments}})
	}
	finish := "stop"
	if len(calls) > 0 {
		finish = "tool_calls"
	}
	chunk, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "finish_reason": finish,
		"delta": map[string]any{"content": content, "tool_calls": toolCalls}}}})
	if err != nil {
		t.Error(err)
		return
	}
	_, _ = fmt.Fprintf(writer, "data: %s\n\ndata: [DONE]\n\n", chunk)
}
