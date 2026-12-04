package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/google/uuid"
	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/approval"
	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/memory"
	"github.com/luo303/mindos/backend/internal/todo"
)

func TestChatESMemoryRecallAndApproval(t *testing.T) {
	endpoint := os.Getenv("MINDOS_TEST_ES_URL")
	if endpoint == "" {
		t.Skip("set MINDOS_TEST_ES_URL for the real ES and PG chat integration")
	}
	conversations, db, owner := newConversationDB(t)
	ctx := t.Context()
	conversation := &Conversation{OwnerID: owner, Title: "长期记忆验收"}
	if err := conversations.Create(ctx, conversation); err != nil {
		t.Fatal(err)
	}
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{endpoint}, Username: os.Getenv("MINDOS_TEST_ES_USERNAME"), Password: os.Getenv("MINDOS_TEST_ES_PASSWORD"),
	})
	if err != nil {
		t.Fatal(err)
	}
	prefix := "mindos-chat-memory-test-" + uuid.NewString()
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		status, _, err := esCall(cleanup, client, http.MethodDelete, "/"+prefix+"-memories-v1", "", nil)
		if err != nil || status != http.StatusOK && status != http.StatusNotFound {
			t.Errorf("clean up chat memory index: status=%d err=%v", status, err)
		}
	})
	index := memory.NewIndex(client, prefix)
	if err := index.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	preferences := memory.NewService(memory.NewRepository(db))
	const archivedText = "Orion 审批：先检查演练清单。"
	const nativeOnlyText = "Nebula：发布后检查接口错误率。"
	item, err := preferences.CreateEntry(ctx, owner, archivedText, memory.Metadata{Category: "project"})
	if err != nil {
		t.Fatal(err)
	}
	if report, err := preferences.ReconcileIndex(ctx, index, owner, true); err != nil || report.Repaired != 1 {
		t.Fatalf("seed ES memory: %+v err=%v", report, err)
	}
	if _, err := preferences.CreateEntry(ctx, owner, nativeOnlyText, memory.Metadata{Category: "project"}); err != nil {
		t.Fatal(err)
	}
	if hits, err := preferences.SearchMemories(ctx, owner, conversation.ID, "Nebula", 6); err != nil || len(hits) != 1 {
		t.Fatalf("PG fallback sentinel: hits=%d err=%v", len(hits), err)
	}
	preferences.WithESRecall(index, nil)
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct{ Messages []agent.ModelMessage }
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		var latestTool string
		for _, message := range payload.Messages {
			if message.Role == "tool" && message.ToolCallID == "memory" {
				latestTool = message.Content
			}
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		switch calls.Add(1) {
		case 1, 4, 6:
			sendTestTurn(t, writer, "", []agent.ModelCall{{ID: "memory", Name: "search_memory", Arguments: `{}`}})
		case 2:
			if !strings.Contains(latestTool, archivedText) {
				t.Error("expected the model to receive the ES hit")
			}
			sendTestTurn(t, writer, "查到了。", []agent.ModelCall{{ID: "todo", Name: "create_todo", Arguments: `{"title":"检查验收"}`}})
		case 3:
			if !strings.Contains(latestTool, "已不可用") || strings.Contains(latestTool, archivedText) {
				t.Error("resumed model should not receive the archived memory")
			}
			sendTestTurn(t, writer, "审批处理完成。", nil)
		case 5:
			if latestTool != "[]" {
				t.Error("archived memory was present in a fresh tool result")
			}
			sendTestTurn(t, writer, "没有可用的记忆。", nil)
		case 7:
			if !strings.Contains(latestTool, "工具执行失败") || strings.Contains(latestTool, nativeOnlyText) {
				t.Error("failed ES must be visible to the model without a PG fallback")
			}
			sendTestTurn(t, writer, "暂时无法检索。", nil)
		default:
			t.Error("unexpected model turn")
			writer.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(model.Close)
	todos := todo.NewService(todo.NewRepository(db))
	approvals := approval.NewService(approval.NewRepository(db))
	resolver := &fakeResolver{resolved: &chatmodel.Resolved{ID: 4, BaseURL: model.URL, Model: "memory-stub", APIKey: "fixture-key"}}
	newService := func() *Service {
		builder := agent.NewBuilder(nil, nil, todos, agent.DefaultLimits(), 8).WithMemorySearch(preferences)
		return NewService(resolver, NewRepository(db), builder, conversations, nil, approvals, nil).WithPreferences(preferences)
	}
	service := newService()
	initial := &fakeEmitter{}
	if err := service.AskInConversation(ctx, owner, conversation.ID, AskInput{Question: "Orion"}, initial); err != nil || !initial.done.AwaitingApproval {
		t.Fatalf("approval pause: %+v err=%v", initial.done, err)
	}
	if _, err := preferences.Update(ctx, owner, item.ID, item.Version, nil, "archived"); err != nil {
		t.Fatal(err)
	}
	items, err := service.ListApprovals(ctx, owner, conversation.ID, "all")
	if err != nil || len(items) != 1 {
		t.Fatalf("approval items=%d err=%v", len(items), err)
	}
	service = newService()
	final := &fakeEmitter{}
	if err := service.DecideApprovalBatch(ctx, owner, initial.done.ApprovalBatchID, []BatchDecision{{ApprovalID: items[0].ID, Decision: "approve"}}, final); err != nil || final.done.AssistantMessageID == 0 {
		t.Fatalf("approval resume: %+v err=%v", final.done, err)
	}
	if created, err := todos.List(ctx, owner, todo.Filter{}); err != nil || len(created) != 1 {
		t.Fatalf("approved todos=%d err=%v", len(created), err)
	}
	ask := func(question, answer string) {
		t.Helper()
		emitter := &fakeEmitter{}
		if err := service.AskInConversation(ctx, owner, conversation.ID, AskInput{Question: question}, emitter); err != nil || emitter.deltas.String() != answer || emitter.done.AssistantMessageID == 0 {
			t.Fatalf("chat response=%q done=%+v err=%v", emitter.deltas.String(), emitter.done, err)
		}
	}
	ask("Orion", "没有可用的记忆。")
	unavailable := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Error(writer, "injected search outage", http.StatusServiceUnavailable)
	}))
	t.Cleanup(unavailable.Close)
	brokenClient, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{unavailable.URL}, DisableRetry: true})
	if err != nil {
		t.Fatal(err)
	}
	preferences.WithESRecall(memory.NewIndex(brokenClient, prefix), nil)
	ask("Nebula", "暂时无法检索。")
	if calls.Load() != 7 {
		t.Fatalf("expected 7 chat model requests, got %d", calls.Load())
	}
}
