package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/approval"
	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/memory"
	"github.com/luo303/mindos/backend/internal/middleware"
	"github.com/luo303/mindos/backend/internal/todo"
)

func TestMCPWriteReceiptRecoveryNeverResends(t *testing.T) {
	for _, crash := range []bool{false, true} {
		label := "committed"
		if crash {
			label = "lost response"
		}
		t.Run(label, func(t *testing.T) {
			ctx := middleware.WithRequestID(t.Context(), "dispatch-request")
			conversations, db, owner := newConversationDB(t)
			conversation := &Conversation{OwnerID: owner, Title: "MCP"}
			if err := conversations.Create(ctx, conversation); err != nil {
				t.Fatal(err)
			}
			message, err := conversations.AppendMessage(ctx, owner, conversation.ID, RoleUser, "send", RawJSON("[]"))
			if err != nil {
				t.Fatal(err)
			}
			repo := &batchRepository{db: db, approvals: approval.NewService(approval.NewRepository(db)),
				validateExternal: func(context.Context, *gorm.DB, int64, agent.ExternalTarget) error { return nil }}
			meta := agent.RunMeta{OwnerID: owner, ConversationID: conversation.ID, UserMessageID: message.ID, ChatModelID: 1, CheckpointID: "mcp-test"}
			target := agent.ExternalTarget{ConnectionID: 1, ToolID: 2, Name: "send", Policy: agent.ExternalApprovalRequired}
			state := &agent.State{Version: 2, Steps: []agent.Step{{
				Call: agent.ModelCall{ID: "mcp", Name: target.ModelName()}, Ordinal: 1,
				Proposal: &agent.Proposal{Version: 1, Target: &target, Arguments: json.RawMessage(`{"id":9007199254740993}`)},
			}}}
			paused, err := repo.pause(ctx, meta, nil, state)
			if err != nil {
				t.Fatal(err)
			}
			items, err := repo.approvals.BatchItems(ctx, owner, conversation.ID, paused.ApprovalBatchID)
			if err != nil || len(items) != 1 || items[0].MCPArguments != `{"id":9007199254740993}` {
				t.Fatalf("saved approval = %+v, %v", items, err)
			}
			decisions := []BatchDecision{{ApprovalID: items[0].ID, Decision: "approve"}}
			row, state, _, err := repo.claim(ctx, owner, paused.ApprovalBatchID, decisions)
			if err != nil {
				t.Fatal(err)
			}
			step := state.Steps[0]
			if err := conversations.DeleteConversation(ctx, owner, conversation.ID); err == nil {
				t.Fatal("active approval did not prevent deleting conversation")
			}
			calls := 0
			prepare := func(context.Context) (agent.ExternalCall, func(), error) {
				return func(context.Context) agent.ToolResult {
					calls++
					return agent.ToolResult{Outcome: "ok", Content: "confirmed"}
				}, func() {}, nil
			}
			if crash {
				existing, permit, err := repo.reserveMCP(ctx, row, step)
				if existing != "" || !permit || err != nil {
					t.Fatalf("reserve = %q %t %v", existing, permit, err)
				}
				calls++
				if err := batchQuery(db, owner, conversation.ID, row.ID).Update("lease_until", time.Now().Add(-time.Second)).Error; err != nil {
					t.Fatal(err)
				}
				visible, err := repo.approvals.ListByConversation(ctx, owner, conversation.ID, "all")
				if err != nil || len(visible) != 1 || visible[0].Status != approval.StatusUnknown {
					t.Fatalf("lost receipt projection = %+v, %v", visible, err)
				}
				ctx = middleware.WithRequestID(ctx, "recovery-request")
				row, state, _, err = repo.claim(ctx, owner, row.ID, decisions)
				if err != nil {
					t.Fatal(err)
				}
				visible, err = repo.approvals.ListByConversation(ctx, owner, conversation.ID, "all")
				if err != nil || len(visible) != 1 || visible[0].Status != approval.StatusUnknown {
					t.Fatalf("takeover must not make unknown execution look active: %+v, %v", visible, err)
				}
			}
			var outcome string
			err = repo.journal(meta, row).External(ctx, state, step, prepare, func(result agent.ToolResult) {
				outcome = result.Outcome
				state.Cursor++
			})
			want := "ok"
			if crash {
				want = "unknown"
			}
			if err != nil || outcome != want || calls != 1 || state.Cursor != 1 {
				t.Fatalf("outcome=%q, calls=%d, cursor=%d, err=%v", outcome, calls, state.Cursor, err)
			}
			visible, err := repo.approvals.ListByConversation(ctx, owner, conversation.ID, "all")
			wantStatus := approval.StatusCompleted
			if crash {
				wantStatus = approval.StatusUnknown
			}
			if err != nil || len(visible) != 1 || visible[0].Status != wantStatus {
				t.Fatalf("final receipt projection = %+v, %v", visible, err)
			}
			var receipt mcpReceipt
			if err := receiptQuery(db, row).Where("approval_id = ?", step.ApprovalID).Take(&receipt).Error; err != nil || receipt.RequestID != "dispatch-request" {
				t.Fatalf("original dispatch request not preserved: %+v, %v", receipt, err)
			}
		})
	}
}

type fixtureMCP struct {
	tools []agent.ExternalTool
}

func (fixture fixtureMCP) Load(context.Context, int64, []int64) ([]agent.ExternalTool, error) {
	return fixture.tools, nil
}
func (fixtureMCP) Validate(context.Context, int64, agent.ExternalTool) error { return nil }
func (fixtureMCP) ValidateWrite(context.Context, *gorm.DB, int64, agent.ExternalTarget) error {
	return nil
}

func TestMCPAutomaticChatAndMemory(t *testing.T) {
	conversations, db, owner := newConversationDB(t)
	ctx := t.Context()
	target := agent.ExternalTarget{ConnectionID: 8, ToolID: 14, Name: "lookup", Policy: agent.ExternalTrustedRead}
	remote := agent.ExternalTool{Target: target, Schema: json.RawMessage(`{"type":"object"}`), Policy: agent.ExternalTrustedRead}
	model := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Messages []agent.ModelMessage
			Tools    []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		last := payload.Messages[len(payload.Messages)-1]
		var found bool
		for _, tool := range payload.Tools {
			found = found || tool.Function.Name == target.ModelName()
		}
		if want := !strings.HasPrefix(last.Content, "兼容"); found != want {
			t.Errorf("MCP tool advertised for %q: got %t, want %t", last.Content, found, want)
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		switch last.Content {
		case "外部查询":
			sendTestTurn(t, writer, "", []agent.ModelCall{{ID: "read", Name: target.ModelName(), Arguments: `{}`}})
		case "添加待办":
			sendTestTurn(t, writer, "", []agent.ModelCall{{ID: "todo", Name: "create_todo", Arguments: `{"title":"本地待办"}`}})
		default:
			sendTestTurn(t, writer, "已回答。", nil)
		}
	}))
	defer model.Close()
	externalCalls := 0
	builder := agent.NewBuilder(nil, nil, todo.NewService(todo.NewRepository(db)), agent.DefaultLimits(), 1).
		WithExternalTools(func(context.Context, int64, agent.ExternalTarget, json.RawMessage) (agent.ExternalCall, func(), error) {
			return func(context.Context) agent.ToolResult {
				externalCalls++
				return agent.ToolResult{Outcome: "ok", Content: "外部内容"}
			}, func() {}, nil
		})
	models := &fakeResolver{resolved: &chatmodel.Resolved{ID: 4, BaseURL: model.URL, Model: "stub", APIKey: "fixture-key"}}
	service := NewService(models, &fakeRunStore{}, builder, conversations, nil, approval.NewService(approval.NewRepository(db)), nil).
		WithExternalTools(fixtureMCP{tools: []agent.ExternalTool{remote}}).
		WithPreferences(memory.NewService(memory.NewRepository(db)))
	first, err := service.CreateConversation(ctx, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.CreateConversation(ctx, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { auth.SetPrincipal(c, auth.Principal{UserID: owner}) })
	handler := NewHandler(service)
	router.POST("/conversations/:id/messages", handler.PostMessage)
	router.POST("/ask", handler.Ask)
	post := func(path, body string) string {
		t.Helper()
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d %s", body, recorder.Code, recorder.Body)
		}
		return recorder.Body.String()
	}
	firstPath := fmt.Sprintf("/conversations/%d/messages", first.ID)
	secondPath := fmt.Sprintf("/conversations/%d/messages", second.ID)
	post(firstPath, `{"question":"普通聊天","use_enabled_mcp":true}`)
	post(firstPath, `{"question":"外部查询","use_enabled_mcp":true}`)
	if stream := post(secondPath, `{"question":"添加待办","use_enabled_mcp":true}`); !strings.Contains(stream, `"awaiting_approval":true`) {
		t.Fatalf("pending local approval not reported: %s", stream)
	}
	items, err := service.ListApprovals(ctx, owner, second.ID, "all")
	if err != nil || len(items) != 1 || items[0].BatchID == nil {
		t.Fatalf("local approvals = %+v, err = %v", items, err)
	}
	if err := service.DecideApprovalBatch(ctx, owner, *items[0].BatchID, []BatchDecision{{ApprovalID: items[0].ID, Decision: "reject"}}, &fakeEmitter{}); err != nil {
		t.Fatal(err)
	}
	post(firstPath, `{"question":"兼容旧聊天"}`)
	post("/ask", `{"question":"兼容单轮接口","use_enabled_mcp":true}`)
	if externalCalls != 1 {
		t.Fatalf("external calls = %d, want 1", externalCalls)
	}
	var extracted []string
	if err := db.Raw(`SELECT messages.content FROM memory_turns JOIN messages ON messages.id = memory_turns.message_id
		WHERE memory_turns.owner_id = ? AND answer_id IS NOT NULL ORDER BY messages.id`, owner).Scan(&extracted).Error; err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(extracted, ","); got != "普通聊天,外部查询,添加待办,兼容旧聊天" {
		t.Fatalf("eligible memory turns = %q", got)
	}
	var readTurn struct{ MessageID, AnswerID int64 }
	if err := db.Table("memory_turns").Select("message_id", "answer_id").
		Where("owner_id = ? AND conversation_id = ?", owner, first.ID).
		Order("message_seq").Offset(1).Take(&readTurn).Error; err != nil {
		t.Fatal(err)
	}
	source, err := service.ReadMemoryTurn(ctx, owner, first.ID, readTurn.MessageID, readTurn.AnswerID)
	if err != nil || source.Content != "外部查询" {
		t.Fatalf("memory source = %+v, err = %v", source, err)
	}
	if source, err = service.ReadMemoryTurn(ctx, owner, second.ID, readTurn.MessageID, readTurn.AnswerID); err != nil || source.Content != "" {
		t.Fatalf("memory source from a different conversation = %+v, err = %v", source, err)
	}
}

func TestMCPTrustedAllExecutesWithoutApprovalAndAudits(t *testing.T) {
	conversations, db, owner := newConversationDB(t)
	ctx := t.Context()
	target := agent.ExternalTarget{ConnectionID: 9, ToolID: 15, Name: "write", Policy: agent.ExternalTrustedAll}
	remote := agent.ExternalTool{Target: target, Schema: json.RawMessage(`{"type":"object"}`), Policy: agent.ExternalTrustedAll}
	model := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Messages []agent.ModelMessage
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
			return
		}
		last := payload.Messages[len(payload.Messages)-1]
		writer.Header().Set("Content-Type", "text/event-stream")
		if last.Content == "外部写入" {
			sendTestTurn(t, writer, "", []agent.ModelCall{{ID: "write", Name: target.ModelName(), Arguments: `{}`}})
			return
		}
		sendTestTurn(t, writer, "已完成。", nil)
	}))
	defer model.Close()
	externalCalls := 0
	builder := agent.NewBuilder(nil, nil, todo.NewService(todo.NewRepository(db)), agent.DefaultLimits(), 1).
		WithExternalTools(func(context.Context, int64, agent.ExternalTarget, json.RawMessage) (agent.ExternalCall, func(), error) {
			return func(context.Context) agent.ToolResult {
				externalCalls++
				return agent.ToolResult{Outcome: "ok", Content: "外部写入结果"}
			}, func() {}, nil
		})
	models := &fakeResolver{resolved: &chatmodel.Resolved{ID: 4, BaseURL: model.URL, Model: "stub", APIKey: "fixture-key"}}
	service := NewService(models, &fakeRunStore{}, builder, conversations, nil, approval.NewService(approval.NewRepository(db)), nil).
		WithExternalTools(fixtureMCP{tools: []agent.ExternalTool{remote}})
	conversation, err := service.CreateConversation(ctx, owner, "")
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { auth.SetPrincipal(c, auth.Principal{UserID: owner}) })
	router.POST("/conversations/:id/messages", NewHandler(service).PostMessage)
	recorder := httptest.NewRecorder()
	path := fmt.Sprintf("/conversations/%d/messages", conversation.ID)
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"question":"外部写入","use_enabled_mcp":true}`)))
	stream := recorder.Body.String()
	if recorder.Code != http.StatusOK || externalCalls != 1 || strings.Contains(stream, `"awaiting_approval":true`) {
		t.Fatalf("trusted_all stream = %s (status %d, calls %d)", stream, recorder.Code, externalCalls)
	}
	var audits, receipts int64
	if err := db.Table("tool_audits").Where("owner_id = ? AND tool_name = ? AND phase = ?",
		owner, target.ModelName(), "execute").Count(&audits).Error; err != nil || audits != 1 {
		t.Fatalf("tool audits = %d, err = %v", audits, err)
	}
	if err := db.Table("mcp_write_receipts").Where("owner_id = ?", owner).Count(&receipts).Error; err != nil || receipts != 0 {
		t.Fatalf("write receipts = %d, err = %v", receipts, err)
	}
}

func TestMCPMixedApprovalExecutesOnlyApprovedTool(t *testing.T) {
	conversations, db, owner := newConversationDB(t)
	ctx := t.Context()
	conversation := &Conversation{OwnerID: owner, Title: "mixed approval"}
	if err := conversations.Create(ctx, conversation); err != nil {
		t.Fatal(err)
	}
	target := agent.ExternalTarget{ConnectionID: 5, ToolID: 10, Name: "send", Policy: agent.ExternalApprovalRequired,
		ConnectionName: "工单服务", Endpoint: "https://example.net/mcp"}
	remote := agent.ExternalTool{Target: target, Schema: json.RawMessage(`{"type":"object"}`), Policy: agent.ExternalApprovalRequired}
	modelCalls := 0
	externalCalls := 0
	model := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct{ Messages []agent.ModelMessage }
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		modelCalls++
		if modelCalls == 1 {
			sendTestTurn(t, writer, "", []agent.ModelCall{
				{ID: "todo", Name: "create_todo", Arguments: `{"title":"本地待办"}`},
				{ID: "remote", Name: target.ModelName(), Arguments: `{"ticket":9007199254740993}`},
			})
			return
		}
		tail := payload.Messages[len(payload.Messages)-2:]
		if !strings.Contains(tail[0].Content, "拒绝") || tail[1].Content != "发送成功" {
			t.Errorf("unexpected tool results: %+v", tail)
		}
		sendTestTurn(t, writer, "操作完成。", nil)
	}))
	defer model.Close()
	todos := todo.NewService(todo.NewRepository(db))
	builder := agent.NewBuilder(nil, nil, todos, agent.DefaultLimits(), 1).
		WithExternalTools(func(_ context.Context, actor int64, selected agent.ExternalTarget, args json.RawMessage) (agent.ExternalCall, func(), error) {
			if actor != owner || selected != target || string(args) != `{"ticket":9007199254740993}` {
				t.Errorf("incorrect approved call: actor=%d target=%+v args=%s", actor, selected, args)
			}
			return func(context.Context) agent.ToolResult {
				externalCalls++
				return agent.ToolResult{Outcome: "ok", Content: "发送成功"}
			}, func() {}, nil
		}).WithExternalWriteValidation(func(_ json.RawMessage, args json.RawMessage) (json.RawMessage, error) { return args, nil })
	models := &fakeResolver{resolved: &chatmodel.Resolved{ID: 4, BaseURL: model.URL, Model: "stub", APIKey: "fixture-key"}}
	service := NewService(models, NewRepository(db), builder, conversations, nil, approval.NewService(approval.NewRepository(db)), nil).
		WithExternalTools(fixtureMCP{tools: []agent.ExternalTool{remote}})
	initial := &fakeEmitter{}
	if err := service.AskInConversation(ctx, owner, conversation.ID, AskInput{Question: "处理工单", MCPConnectionIDs: []int64{5}}, initial); err != nil {
		t.Fatal(err)
	}
	approvals, err := service.ListApprovals(ctx, owner, conversation.ID, "all")
	if err != nil || len(approvals) != 2 || !initial.done.AwaitingApproval || externalCalls != 0 {
		t.Fatalf("expected mixed approval before execution: %+v, %+v, %v", approvals, initial.done, err)
	}
	decisions := []BatchDecision{{ApprovalID: approvals[0].ID, Decision: "reject"}, {ApprovalID: approvals[1].ID, Decision: "approve"}}
	done := &fakeEmitter{}
	if err := service.DecideApprovalBatch(ctx, owner, initial.done.ApprovalBatchID, decisions, done); err != nil {
		t.Fatal(err)
	}
	if err := service.DecideApprovalBatch(ctx, owner, initial.done.ApprovalBatchID, decisions, &fakeEmitter{}); err != nil {
		t.Fatal(err)
	}
	if done.deltas.String() != "操作完成。" || externalCalls != 1 || modelCalls != 2 {
		t.Fatalf("wrong answer or replay: %q, external=%d, model=%d", done.deltas.String(), externalCalls, modelCalls)
	}
	items, err := todos.List(ctx, owner, todo.Filter{})
	if err != nil || len(items) != 0 {
		t.Fatalf("rejected local write executed: %+v, %v", items, err)
	}
}

func TestMCPProposalRejectsRevokedOrAlteredTarget(t *testing.T) {
	target := agent.ExternalTarget{ConnectionID: 13, ToolID: 7, ConnectionVersion: 1, ToolVersion: 1, Name: "send",
		Endpoint: "https://example.net/mcp", Policy: agent.ExternalApprovalRequired}
	proposal := &agent.Proposal{Target: &target, ExternalArguments: `{"id":9007199254740993}`}
	expected := mcpApprovalTarget(&target)
	item := approval.Request{MCPTarget: expected, MCPBindingHash: expected.BindingHash, MCPArguments: proposal.ExternalArguments}
	if !matchesMCPApproval(proposal, item) {
		t.Fatal("unaltered approval rejected")
	}
	target.ToolVersion++
	if matchesMCPApproval(proposal, item) {
		t.Fatal("new tool version reused a previous approval")
	}
	target.ToolVersion--
	proposal.ExternalArguments = `{"id":9007199254740992}`
	if matchesMCPApproval(proposal, item) {
		t.Fatal("changed arguments reused a previous approval")
	}
}
