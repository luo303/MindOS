package memory

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMemorySearchSupportsBroaderQueriesWithinTextBudgetIntegration(t *testing.T) {
	service, db, owner, _ := setupMemory(t)
	ctx := t.Context()
	var conversation int64
	if err := db.Raw("INSERT INTO conversations(owner_id) VALUES (?) RETURNING id", owner).Scan(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	for index := range 10 {
		if _, err := service.CreateEntry(ctx, owner, fmt.Sprintf("里程碑 %d", index), Metadata{Category: "project"}); err != nil {
			t.Fatal(err)
		}
		if _, err := service.CreateEntry(ctx, owner, fmt.Sprintf("实现背景 %d %s", index, strings.Repeat("详", 240)), Metadata{Category: "project"}); err != nil {
			t.Fatal(err)
		}
	}
	if hits, err := service.SearchMemories(ctx, owner, conversation, "里程碑", 10); err != nil || len(hits) != 10 {
		t.Fatalf("expected 10 short hits, got %d: %v", len(hits), err)
	}
	hits, err := service.SearchMemories(ctx, owner, conversation, "实现背景", 10)
	if err != nil || len(hits) != 6 {
		t.Fatalf("expected 6 long hits within budget, got %d: %v", len(hits), err)
	}
	var length int
	for _, hit := range hits {
		length += utf8.RuneCountInString(hit.Text)
	}
	if length > searchTextBudget {
		t.Fatalf("memory snippets exceeded total text budget: %d", length)
	}
}

func TestExtractionRetrievalFindsOldAndSemanticMatchesIntegration(t *testing.T) {
	service, db, owner, other := setupMemory(t)
	ctx := t.Context()
	old, err := service.CreateEntry(ctx, owner, "第一阶段的里程碑是潮汐对账", Metadata{Category: "project", Scope: "白鹭工坊"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateEntry(ctx, other, "潮汐对账", Metadata{Category: "project"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO memories(owner_id, key, value, category, status, version, updated_at)
		SELECT ?, 'filler:' || n, 'unrelated filler ' || n, 'profile', 'active', 1, now() FROM generate_series(1, 310) AS n`, owner).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE memories SET updated_at = now() - interval '1 year' WHERE owner_id = ? AND id = ?", owner, old.ID).Error; err != nil {
		t.Fatal(err)
	}
	groups, err := service.extractionMatches(ctx, owner, []string{"潮汐对账", "此前有什么阶段性成果"})
	if err != nil || len(groups[0]) != 1 || groups[0][0].ID != old.ID {
		t.Fatalf("old scoped memory was missed: %+v, %v", groups, err)
	}
	service.WithEmbeddings(searchTestEmbedder{}, "test", "test")
	if err := service.indexMemoryVectors(ctx); err != nil {
		t.Fatal(err)
	}
	groups, err = service.extractionMatches(ctx, owner, []string{"此前有什么阶段性成果"})
	if err != nil || len(groups) != 1 || len(groups[0]) == 0 || groups[0][0].ID != old.ID || !groups[0][0].closeVector {
		t.Fatalf("semantic-only memory was missed: %+v, %v", groups, err)
	}
}

func TestExtractionContextSharesSlotsAmongTopics(t *testing.T) {
	groups := make([][]searchRow, 3)
	for topic := range groups {
		for rank := range 8 {
			groups[topic] = append(groups[topic], searchRow{ID: int64(topic*10 + rank + 1), Value: fmt.Sprint(topic)})
		}
	}
	items := extractionContext(groups, 4)
	if len(items) != 4 || items[0].ID != 1 || items[1].ID != 11 || items[2].ID != 21 || items[3].ID != 2 {
		t.Fatalf("first topic drowned out the others: %+v", items)
	}
}

func TestMemorySearchFusesRanksWithoutDroppingSemanticOnlyHits(t *testing.T) {
	word := []searchRow{{ID: 1}, {ID: 2}}
	semantic := []searchRow{{ID: 3}, {ID: 2}}
	got := mergeSearchRows(word, semantic, 3)
	if len(got) != 3 || got[0].ID != 2 || got[2].ID != 3 {
		t.Fatalf("unexpected fused ranking: %+v", got)
	}
}

func TestMemorySearchValidatesBeforeCountingRanksAndLimiting(t *testing.T) {
	words := []searchRow{{ID: 10, Version: 1}, {ID: 30, Version: 1}, {ID: 20, Version: 2}, {ID: 20, Version: 2}}
	semantic := []searchRow{{ID: 20, Version: 1}, {ID: 30, Version: 1}}
	current := map[int64]searchRow{
		20: {ID: 20, Version: 2, Value: "另一条当前记忆"},
		30: {ID: 30, Version: 1, Value: "从 PG 读取的正文"},
	}
	hits := rankedMemoryHits(validateSearchRows(words, current), validateSearchRows(semantic, current), 1)
	if len(hits) != 1 || hits[0].ID != 30 || hits[0].Text != "从 PG 读取的正文" {
		t.Fatalf("invalid and repeated votes displaced the valid result: %+v", hits)
	}
}

type searchTestEmbedder struct{}

func (searchTestEmbedder) Embed(_ context.Context, texts []string) ([][]float32, int64, error) {
	result := make([][]float32, len(texts))
	for index := range result {
		result[index] = make([]float32, 1024)
		result[index][0] = 1
	}
	return result, 0, nil
}

func TestMemorySearchRanksNamedProjectsWithoutScopeIntegration(t *testing.T) {
	service, db, owner, other := setupMemory(t)
	ctx := t.Context()
	var conversation int64
	if err := db.Raw("INSERT INTO conversations(owner_id) VALUES (?) RETURNING id", owner).Scan(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	target, err := service.CreateEntry(ctx, owner, "白鹭工坊项目的第一个里程碑叫潮汐对账", Metadata{Category: "project", Scope: "白鹭工坊项目"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateEntry(ctx, owner, "墨丘工作台项目的第一个里程碑叫银线校准", Metadata{Category: "project", Scope: "墨丘工作台项目"}); err != nil {
		t.Fatal(err)
	}
	foreign, err := service.CreateEntry(ctx, other, "白鹭工坊项目的第一个里程碑叫越界样本", Metadata{Category: "project", Scope: "白鹭工坊项目"})
	if err != nil {
		t.Fatal(err)
	}
	archived, err := service.CreateEntry(ctx, owner, "白鹭工坊项目的第一个里程碑叫旧名称", Metadata{Category: "project", Scope: "白鹭工坊项目"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Update(ctx, owner, archived.ID, archived.Version, nil, "archived"); err != nil {
		t.Fatal(err)
	}
	const question = "白鹭工坊项目的第一个里程碑固定名称是什么"
	hits, err := service.SearchMemories(ctx, owner, conversation, question, 5)
	if err != nil || len(hits) == 0 || hits[0].ID != target.ID {
		t.Fatalf("explicit project in question did not rank first: %+v, %v", hits, err)
	}
	for _, hit := range hits {
		if hit.ID == foreign.ID || hit.ID == archived.ID {
			t.Fatalf("ineligible memory returned: %+v", hit)
		}
	}
}

func TestMemorySearchSemanticAndKeywordFallbackIntegration(t *testing.T) {
	service, db, owner, other := setupMemory(t)
	ctx := context.Background()
	var conversation int64
	if err := db.Raw("INSERT INTO conversations(owner_id) VALUES (?) RETURNING id", owner).Scan(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	entry, err := service.CreateEntry(ctx, owner, "采用异步索引", Metadata{Category: "project", Scope: "MindOS"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateEntry(ctx, other, "其他账号的架构决定", Metadata{Category: "project", Scope: "MindOS"}); err != nil {
		t.Fatal(err)
	}
	service.WithEmbeddings(searchTestEmbedder{}, "test", "test")
	for range 2 {
		if err := service.indexMemoryVectors(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if hits, err := service.SearchMemories(ctx, owner, conversation, "此前达成哪些技术共识", 4); err != nil || len(hits) != 1 || hits[0].ID != entry.ID {
		t.Fatalf("semantic-only result lost or tenant filter escaped: %+v, %v", hits, err)
	}
	service.WithEmbeddings(nil, "", "")
	if hits, err := service.SearchMemories(ctx, owner, conversation, "异步索引", 4); err != nil || len(hits) != 1 || hits[0].ID != entry.ID {
		t.Fatalf("keyword-only result lost: %+v, %v", hits, err)
	}
	disabled := true
	if _, err := service.SetSettings(ctx, owner, conversation, "", &disabled); err != nil {
		t.Fatal(err)
	}
	if hits, err := service.SearchMemories(ctx, owner, conversation, "异步索引", 4); err != nil || len(hits) != 0 {
		t.Fatalf("off conversation got memory: %+v, %v", hits, err)
	}
}
