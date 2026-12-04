package memory

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/luo303/mindos/backend/internal/platform"
)

type comparisonEmbedder map[string]int

func (embedder comparisonEmbedder) Embed(_ context.Context, texts []string) ([][]float32, int64, error) {
	vectors := make([][]float32, len(texts))
	for position, text := range texts {
		coordinate, ok := embedder[text]
		if !ok {
			return nil, 0, errors.New("unregistered comparison embedding input")
		}
		vectors[position] = make([]float32, 1024)
		vectors[position][coordinate] = 1
	}
	return vectors, 0, nil
}

type comparisonQueryVectors map[string][]float32

func (vectors comparisonQueryVectors) Embed(_ context.Context, texts []string) ([][]float32, int64, error) {
	result := make([][]float32, len(texts))
	for position, text := range texts {
		vector, ok := vectors[text]
		if !ok {
			return nil, 0, errors.New("unregistered comparison query")
		}
		result[position] = vector
	}
	return result, 0, nil
}

func TestMemoryESRecallComparison(t *testing.T) {
	topics := []string{
		"星河审批：写入待办前必须收齐整批决定。",
		"Atlas runbook：发布前检查数据库备份。",
		"产品发布清单：上线后观察错误率和积压。",
		"接口鉴权：会话令牌只允许访问所属账号的数据。",
	}
	type queryCase struct {
		label, text string
		wanted      int
	}
	queries := []queryCase{
		{"proper_name", "星河审批", 0},
		{"paraphrase", "还差一个人没点确认时能不能创建任务？", 0},
		{"mixed_language", "Atlas runbook 发布前的备份", 1},
		{"broad", "上线之后要关注哪些指标？", 2},
		{"no_match", "香蕉面包的烘烤温度", -1},
		{"zero_overlap", "zxsaffrondustqvk", -1},
	}
	fixed := comparisonEmbedder{}
	for position, text := range topics {
		fixed["project  "+text] = position + 1
	}
	for _, query := range queries {
		fixed[query.text] = query.wanted + 1
	}
	compare := func(t *testing.T, embedder Embedder, endpoint, model string, deterministic bool) {
		index := liveMemoryIndex(t)
		service, db, owner, _ := setupMemory(t)
		ctx := t.Context()
		var conversation int64
		if err := db.Raw("INSERT INTO conversations(owner_id) VALUES (?) RETURNING id", owner).Scan(&conversation).Error; err != nil {
			t.Fatal(err)
		}
		ids := make([]int64, 0, len(topics))
		for _, value := range topics {
			item, err := service.CreateEntry(ctx, owner, value, Metadata{Category: "project"})
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, item.ID)
		}
		service.WithEmbeddings(embedder, endpoint, model)
		if err := service.indexMemoryVectors(ctx); err != nil {
			t.Fatal(err)
		}
		var vectors int64
		if err := db.Table("memory_vectors").Where("embedding IS NOT NULL").Count(&vectors).Error; err != nil || vectors != int64(len(topics)) {
			t.Fatalf("fixtures with vectors=%d err=%v", vectors, err)
		}
		if report, err := service.ReconcileIndex(ctx, index, owner, true); err != nil || report.Repaired != len(topics) {
			t.Fatalf("seed index: %+v err=%v", report, err)
		}
		queryTexts := make([]string, len(queries))
		for position, query := range queries {
			queryTexts[position] = query.text
		}
		prepared, _, err := embedder.Embed(ctx, queryTexts)
		if err != nil || len(prepared) != len(queryTexts) {
			t.Fatalf("prepare comparison queries: vectors=%d err=%v", len(prepared), err)
		}
		queryVectors := comparisonQueryVectors{}
		for position, vector := range prepared {
			if !validMemoryVector(vector) {
				t.Fatalf("invalid query vector for %s", queries[position].label)
			}
			queryVectors[queryTexts[position]] = vector
		}
		service.WithEmbeddings(queryVectors, endpoint, model)
		for _, query := range queries {
			var ranks, extras [2]int
			for route, recall := range []*Index{nil, index} {
				service.WithESRecall(recall, nil)
				hits, err := service.SearchMemories(ctx, owner, conversation, query.text, 6)
				if err != nil {
					t.Fatalf("%s route=%d: %v", query.label, route, err)
				}
				for position, hit := range hits {
					if query.wanted >= 0 && hit.ID == ids[query.wanted] {
						ranks[route] = position + 1
					} else {
						extras[route]++
					}
				}
			}
			t.Logf("%s rank(0=miss or no target) PG=%d ES=%d extras PG=%d ES=%d", query.label, ranks[0], ranks[1], extras[0], extras[1])
			if deterministic && (query.wanted >= 0 && (ranks[0] == 0 || ranks[1] == 0) || query.label == "zero_overlap" && extras != [2]int{}) {
				t.Errorf("%s: unexpected controlled-fixture results", query.label)
			}
		}
	}
	t.Run("fixed_vectors", func(t *testing.T) { compare(t, fixed, "fixture", "fixture", true) })
	t.Run("configured_provider", func(t *testing.T) {
		endpoint, key, model := os.Getenv("MINDOS_TEST_MEMORY_EMBEDDING_BASE"), os.Getenv("MINDOS_TEST_MEMORY_EMBEDDING_KEY"), os.Getenv("MINDOS_TEST_MEMORY_EMBEDDING_MODEL")
		if endpoint == "" || key == "" || model == "" {
			t.Skip("set test-only embedding base, key and model to compare real embeddings on synthetic text")
		}
		embedder, err := platform.NewEmbedder(platform.EmbeddingOptions{APIBase: endpoint, APIKey: key, Model: model, Dimensions: 1024})
		if err != nil {
			t.Fatal(err)
		}
		compare(t, embedder, endpoint, model, false)
	})
}
