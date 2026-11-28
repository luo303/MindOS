package agent

import (
	"context"
	"testing"
)

type memoryToolStub struct {
	owner, conversation int64
	limit               int
	audit               string
}

func (stub *memoryToolStub) SearchMemories(_ context.Context, owner, conversation int64, _, _ string, limit int) ([]MemoryHit, error) {
	stub.owner, stub.conversation, stub.limit = owner, conversation, limit
	return []MemoryHit{{ID: 1, Text: "使用 Go"}}, nil
}

func (stub *memoryToolStub) AuditMemorySearch(_ context.Context, _, _ int64, _, outcome string, _ int) error {
	stub.audit = outcome
	return nil
}

func TestMemoryToolValidatesAndUsesHostTenant(t *testing.T) {
	stub := &memoryToolStub{}
	search, err := newMemoryTool(stub, 17, RunMeta{ConversationID: 22, CheckpointID: "checkpoint"}, newToolBudget(2))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := search.InvokableRun(context.Background(), `{"query":" ","limit":6}`); err == nil || stub.owner != 0 || stub.audit != "invalid" {
		t.Fatalf("invalid arguments reached retrieval: %+v, %v", stub, err)
	}
	if _, err := search.InvokableRun(context.Background(), `{"query":"之前的技术方案"}`); err != nil || stub.owner != 17 || stub.conversation != 22 || stub.limit != 4 || stub.audit != "ok" {
		t.Fatalf("unexpected retrieval/audit: %+v, %v", stub, err)
	}
}
