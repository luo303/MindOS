package agent

import (
	"context"
	"strings"
	"testing"
)

type memoryToolStub struct {
	owner, conversation int64
	limit               int
	query               string
}

func (*memoryToolStub) VisibleMemoryVersions(context.Context, int64, []int64) (map[int64]int, error) {
	return nil, nil
}

func (stub *memoryToolStub) SearchMemories(_ context.Context, owner, conversation int64, query string, limit int) ([]MemoryHit, error) {
	stub.owner, stub.conversation, stub.limit = owner, conversation, limit
	stub.query = query
	return []MemoryHit{{ID: 1, Text: "使用 Go"}}, nil
}

func TestMemoryToolValidatesAndUsesHostTenant(t *testing.T) {
	stub := &memoryToolStub{}
	search := readTool("search_memory", "", `{}`, nil, func(ctx context.Context, input memorySearchInput) ([]MemoryHit, error) {
		return searchMemories(ctx, input, stub, 17, 22, "")
	})
	if _, err := search.read(context.Background(), `{"query":" ","limit":11}`); err == nil || stub.owner != 0 {
		t.Fatalf("invalid arguments reached retrieval: %+v, %v", stub, err)
	}
	if _, err := search.read(context.Background(), `{}`); err == nil || stub.owner != 0 {
		t.Fatalf("search with no usable query reached retrieval: %+v, %v", stub, err)
	}
	if _, err := search.read(context.Background(), `{"query":"之前的技术方案","owner_id":99}`); err == nil || stub.owner != 0 {
		t.Fatalf("model supplied tenant reached retrieval: %+v, %v", stub, err)
	}
	if _, err := search.read(context.Background(), `{"query":"之前的技术方案"}`); err != nil || stub.owner != 17 || stub.conversation != 22 || stub.limit != 6 || stub.query != "之前的技术方案" {
		t.Fatalf("unexpected retrieval: %+v, %v", stub, err)
	}
	if _, err := search.read(t.Context(), `{"query":"技术背景、偏好与项目决定","limit":10}`); err != nil || stub.limit != 10 {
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
		{"question keeps full length", longQuestion, `{"query":"额外词"}`, longQuestion},
	} {
		t.Run(test.name, func(t *testing.T) {
			stub := &memoryToolStub{}
			search := readTool("search_memory", "", `{}`, nil, func(ctx context.Context, input memorySearchInput) ([]MemoryHit, error) {
				return searchMemories(ctx, input, stub, 17, 22, test.question)
			})
			if _, err := search.read(t.Context(), test.input); err != nil || stub.query != test.expected {
				t.Fatalf("query=%q, err=%v", stub.query, err)
			}
		})
	}
}
