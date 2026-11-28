package memory

import (
	"context"
	"testing"
)

func TestMemorySearchFusesRanksWithoutDroppingSemanticOnlyHits(t *testing.T) {
	word := []searchRow{{ID: 1}, {ID: 2}}
	semantic := []searchRow{{ID: 3}, {ID: 2}}
	got := mergeSearchRows(word, semantic, 3)
	if len(got) != 3 || got[0].ID != 2 || got[2].ID != 3 {
		t.Fatalf("unexpected fused ranking: %+v", got)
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
