package agent

import (
	"context"
	"strings"
	"testing"
)

type memoryToolStub struct {
	owner, conversation int64
	limit               int
	audit               string
	query               string
}

func (stub *memoryToolStub) SearchMemories(_ context.Context, owner, conversation int64, query string, limit int) ([]MemoryHit, error) {
	stub.owner, stub.conversation, stub.limit = owner, conversation, limit
	stub.query = query
	return []MemoryHit{{ID: 1, Text: "使用 Go"}}, nil
}

func (stub *memoryToolStub) AuditMemorySearch(_ context.Context, _, _ int64, _, outcome string, _ int) error {
	stub.audit = outcome
	return nil
}

func TestMemoryToolValidatesAndUsesHostTenant(t *testing.T) {
	stub := &memoryToolStub{}
	search, err := newMemoryTool(stub, 17, RunMeta{ConversationID: 22, CheckpointID: "checkpoint"}, "", newToolBudget(4))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := search.InvokableRun(context.Background(), `{"query":" ","limit":11}`); err == nil || stub.owner != 0 || stub.audit != "invalid" {
		t.Fatalf("invalid arguments reached retrieval: %+v, %v", stub, err)
	}
	if _, err := search.InvokableRun(context.Background(), `{}`); err == nil || stub.owner != 0 || stub.audit != "invalid" {
		t.Fatalf("search with no usable query reached retrieval: %+v, %v", stub, err)
	}
	if _, err := search.InvokableRun(context.Background(), `{"query":"之前的技术方案","owner_id":99}`); err != nil || stub.owner != 17 || stub.conversation != 22 || stub.limit != 6 || stub.audit != "ok" || stub.query != "之前的技术方案" {
		t.Fatalf("unexpected retrieval/audit: %+v, %v", stub, err)
	}
	if _, err := search.InvokableRun(t.Context(), `{"query":"技术背景、偏好与项目决定","limit":10}`); err != nil || stub.limit != 10 {
		t.Fatalf("broader query did not receive the extended budget: %+v, %v", stub, err)
	}
}

func TestMemoryToolPreservesOriginalQuestion(t *testing.T) {
	const question = "白鹭工坊项目的第一个里程碑固定名称是什么"
	longQuestion := strings.Repeat("问", MemoryQueryMaxRunes)
	for _, test := range []struct {
		name, question, input, expected string
	}{
		{"default", question, `{}`, question},
		{"query supplement", question, `{"query":"项目决策"}`, question + " 项目决策"},
		{"no duplicate", question, `{"query":"里程碑"}`, question},
		{"legacy scope ignored", question, `{"scope":"另一个项目"}`, question},
		{"question keeps full length", longQuestion, `{"query":"额外词"}`, longQuestion},
	} {
		t.Run(test.name, func(t *testing.T) {
			stub := &memoryToolStub{}
			search, err := newMemoryTool(stub, 17, RunMeta{ConversationID: 22}, test.question, newToolBudget(1))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := search.InvokableRun(t.Context(), test.input); err != nil || stub.query != test.expected {
				t.Fatalf("query=%q, err=%v", stub.query, err)
			}
		})
	}
}
