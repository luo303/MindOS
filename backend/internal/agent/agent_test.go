package agent

import (
	"context"
	"encoding/json"
	"testing"
)

func TestRegistryAllocatesSequentialNumbers(t *testing.T) {
	r := NewRegistry()
	first := r.Register([]Hit{{ChunkID: 10}, {ChunkID: 11}})
	if len(first) != 2 || first[0].N != 1 || first[1].N != 2 {
		t.Fatalf("first batch numbering = %+v", first)
	}

	// 第二轮从 3 开始：编号在全 run 内单调，不复用 1、2。
	second := r.Register([]Hit{{ChunkID: 20}})
	if second[0].N != 3 {
		t.Fatalf("second batch started at %d, want 3", second[0].N)
	}
	if size := len(r.All()); size != 3 {
		t.Errorf("registry size = %d, want 3", size)
	}
}

func TestRegistryReusesNumberForSameChunk(t *testing.T) {
	r := NewRegistry()
	r.Register([]Hit{{ChunkID: 10}})

	// 模型换关键词又查到同一段：必须复用编号 1。
	// 给新编号会让答案里出现 [1] 和 [2] 指向同一处，用户点进去发现一样。
	again := r.Register([]Hit{{ChunkID: 10}, {ChunkID: 99}})
	if again[0].N != 1 {
		t.Errorf("same chunk got number %d, want 1", again[0].N)
	}
	if again[1].N != 2 {
		t.Errorf("new chunk got number %d, want 2", again[1].N)
	}
	if size := len(r.All()); size != 2 {
		t.Errorf("registry size = %d, want 2", size)
	}
}

func TestRegistryGet(t *testing.T) {
	r := NewRegistry()
	r.Register([]Hit{{ChunkID: 10, Title: "标题"}})

	got, ok := r.Get(1)
	if !ok || got.ChunkID != 10 || got.Title != "标题" {
		t.Fatalf("Get(1) = %+v, %v", got, ok)
	}
	// 0、负数、超出范围都必须判"不存在"：越界编号要能让上层判 ungrounded。
	for _, n := range []int{0, -1, 2, 100} {
		if _, ok := r.Get(n); ok {
			t.Errorf("Get(%d) reported an entry", n)
		}
	}
}

func TestRegistryAllReturnsCopy(t *testing.T) {
	r := NewRegistry()
	r.Register([]Hit{{ChunkID: 10}})

	snapshot := r.All()
	snapshot[0].ChunkID = 999
	// 拿到的是副本：改了它不会污染 registry，否则落库的引用会被人误改。
	again, _ := r.Get(1)
	if again.ChunkID != 10 {
		t.Errorf("registry was mutated through All(): %d", again.ChunkID)
	}
}

func TestTruncateRunes(t *testing.T) {
	// 按码点截断：按字节切会把一个汉字劈成两半，JSON 编码后变成替换字符。
	if got := truncateRunes("一二三四五", 3); got != "一二三…" {
		t.Errorf("truncateRunes = %q", got)
	}
	if got := truncateRunes("abc", 10); got != "abc" {
		t.Errorf("short string changed: %q", got)
	}
	if got := truncateRunes("abc", 0); got != "" {
		t.Errorf("limit 0 = %q, want empty", got)
	}
}

// fakeRetriever 记录收到的参数并返回预设结果。
type fakeRetriever struct {
	hits  []Hit
	err   error
	calls int
	// gotOwner 断言工具检索带上了当前用户：漏传会答到别人的知识库里。
	gotOwner int64
	gotQ     string
	gotN     int
}

func (f *fakeRetriever) Search(_ context.Context, ownerID int64, query string, limit int) ([]Hit, error) {
	f.calls++
	f.gotOwner = ownerID
	f.gotQ = query
	f.gotN = limit
	return f.hits, f.err
}

func TestSearchToolRegistersHits(t *testing.T) {
	retriever := &fakeRetriever{hits: []Hit{{ChunkID: 7, Title: "文档", Seq: 3, Content: "正文"}}}
	registry := NewRegistry()
	var pushed []Numbered
	out, err := searchKnowledge(t.Context(), searchInput{Query: "  Redis 集群 ", Limit: 5}, retriever, 42, registry, 8, func(items []Numbered) { pushed = append(pushed, items...) })
	if err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	// 查询词要被 trim 再传给检索：带着空格去做向量化，召回质量会莫名其妙地差。
	if retriever.gotOwner != 42 {
		t.Errorf("owner = %d, want 42", retriever.gotOwner)
	}
	if retriever.gotQ != "Redis 集群" {
		t.Errorf("query = %q, want trimmed", retriever.gotQ)
	}
	if retriever.gotN != 5 {
		t.Errorf("limit = %d, want 5", retriever.gotN)
	}
	if size := len(registry.All()); size != 1 {
		t.Fatalf("registry size = %d, want 1", size)
	}
	// 宿主靠这个回调发 retrieval 事件：漏了它，前端就永远看不到"本次依据"。
	if len(pushed) != 1 || pushed[0].N != 1 || pushed[0].ChunkID != 7 {
		t.Fatalf("onHits = %+v, want one numbered hit", pushed)
	}

	parsed := out
	if len(parsed) != 1 || parsed[0].N != 1 {
		t.Fatalf("parsed output = %+v", parsed)
	}
	if parsed[0].Content != "正文" || parsed[0].Section != 3 {
		t.Errorf("output fields = %+v", parsed[0])
	}
}

func TestSearchToolRejectsEmptyQuery(t *testing.T) {
	retriever := &fakeRetriever{}
	if _, err := searchKnowledge(t.Context(), searchInput{Query: "   "}, retriever, 42, NewRegistry(), 8, nil); err == nil {
		t.Fatal("empty query should fail")
	}
	// 空查询不该浪费一次向量化 + 两路 SQL。
	if retriever.calls != 0 {
		t.Errorf("retriever called %d times for an empty query", retriever.calls)
	}
}

func TestSearchToolEmptyResultIsNotAnError(t *testing.T) {
	out, err := searchKnowledge(t.Context(), searchInput{Query: "找不到"}, &fakeRetriever{}, 42, NewRegistry(), 8, nil)
	if err != nil {
		t.Fatalf("empty result should not be an error: %v", err)
	}
	// 返回空数组而不是错误：报错会让模型以为工具坏了，转而编内容填空。
	if raw, err := json.Marshal(out); err != nil || string(raw) != "[]" {
		t.Errorf("output = %q, want []: %v", raw, err)
	}
}
