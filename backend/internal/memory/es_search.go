package memory

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/luo303/mindos/backend/internal/agent"
	"go.uber.org/zap"
)

// WithESRecall opts in to Elasticsearch candidate selection, without a PG fallback.
func (service *Service) WithESRecall(index *Index, log *zap.Logger) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	service.esRecall, service.searchLog = index, log
	return service
}

func (index *Index) search(ctx context.Context, owner int64, query, modelKey string, vector []float32, width int) ([]searchRow, error) {
	ctx, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	filters := []any{
		map[string]any{"term": map[string]any{"owner_id": owner}},
		map[string]any{"term": map[string]any{"status": active}},
		map[string]any{"bool": map[string]any{"minimum_should_match": 1, "should": []any{
			map[string]any{"bool": map[string]any{"must_not": map[string]any{"exists": map[string]any{"field": "expires_at"}}}},
			map[string]any{"range": map[string]any{"expires_at": map[string]any{"gt": "now"}}},
		}}},
	}
	body := map[string]any{"size": width, "_source": []string{"memory_id", "version"}, "track_total_hits": false}
	if len(vector) > 0 {
		filters = append(filters, map[string]any{"term": map[string]any{"model_key": modelKey}})
		body["knn"] = map[string]any{
			"field": "embedding", "query_vector": vector, "k": width,
			"num_candidates": max(100, 2*width), "similarity": 0.45, "filter": filters,
		}
	} else {
		body["query"] = map[string]any{"bool": map[string]any{
			"filter": filters,
			"must":   map[string]any{"multi_match": map[string]any{"query": query, "fields": []string{"value", "scope"}}},
		}}
	}
	var result struct {
		TimedOut bool                 `json:"timed_out"`
		Shards   struct{ Failed int } `json:"_shards"`
		Hits     struct {
			Hits []struct {
				Source struct {
					ID      int64 `json:"memory_id"`
					Version int   `json:"version"`
				} `json:"_source"`
			}
		}
	}
	status, err := index.request(ctx, http.MethodPost, "/"+index.alias+"/_search?allow_partial_search_results=false", body, &result)
	if err != nil {
		return nil, err
	}
	if status >= 300 || result.TimedOut || result.Shards.Failed != 0 {
		return nil, fmt.Errorf("memory index search unavailable: status=%d timed_out=%t failed_shards=%d", status, result.TimedOut, result.Shards.Failed)
	}
	rows := make([]searchRow, 0, min(len(result.Hits.Hits), width))
	for _, hit := range result.Hits.Hits[:min(len(result.Hits.Hits), width)] {
		if hit.Source.ID > 0 && hit.Source.Version > 0 {
			rows = append(rows, searchRow{ID: hit.Source.ID, Version: hit.Source.Version})
		}
	}
	return rows, nil
}

type esSearchResult struct {
	rows []searchRow
	err  error
}

func (service *Service) esCandidates(ctx context.Context, owner int64, query string, width int, words, semantic bool, vector []float32, queryEmbedding bool) (esSearchResult, esSearchResult, []float32) {
	var wordResult, vectorResult esSearchResult
	var wordResults chan esSearchResult
	if words {
		wordResults = make(chan esSearchResult, 1)
		go func() {
			rows, err := service.esRecall.search(ctx, owner, query, "", nil, width)
			wordResults <- esSearchResult{rows: rows, err: err}
		}()
	}
	if semantic && queryEmbedding {
		vectorCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		vectors, _, err := service.embedder.Embed(vectorCtx, []string{query})
		cancel()
		if err == nil && len(vectors) == 1 && validMemoryVector(vectors[0]) {
			vector = vectors[0]
		} else {
			vectorResult.err = errors.New("memory query embedding unavailable")
		}
	}
	if semantic && len(vector) > 0 {
		vectorResult.rows, vectorResult.err = service.esRecall.search(ctx, owner, query, service.modelKey, vector, width)
	}
	if words {
		wordResult = <-wordResults
		if wordResult.err != nil && ctx.Err() == nil {
			service.searchLog.Warn("memory BM25 unavailable", zap.Error(wordResult.err))
		}
	}
	if vectorResult.err != nil && ctx.Err() == nil {
		service.searchLog.Warn("memory vector search unavailable", zap.Error(vectorResult.err))
	}
	return wordResult, vectorResult, vector
}

func (service *Service) searchES(ctx context.Context, owner, conversation int64, query string, limit int) ([]agent.MemoryHit, error) {
	width := max(24, 3*limit)
	useVectors := service.embedder != nil
	words, semantic, vector := service.esCandidates(ctx, owner, query, width, true, useVectors, nil, useVectors)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if words.err != nil && (!useVectors || semantic.err != nil) {
		return nil, errors.New("memory ES search unavailable")
	}
	current, enabled, err := service.repo.currentSearchRows(ctx, owner, conversation, words.rows, semantic.rows)
	if err != nil || !enabled {
		return nil, err
	}
	validWords, validSemantic := validateSearchRows(words.rows, current), validateSearchRows(semantic.rows, current)
	expandWords := len(words.rows) == width && len(validWords) < width
	expandSemantic := len(semantic.rows) == width && len(validSemantic) < width
	if len(validWords) < len(words.rows) || len(validSemantic) < len(semantic.rows) {
		service.searchLog.Debug("discarded non-current memory candidates", zap.Int("bm25", len(words.rows)-len(validWords)), zap.Int("knn", len(semantic.rows)-len(validSemantic)))
	}
	if (expandWords || expandSemantic) && len(mergeSearchRows(validWords, validSemantic, limit)) < limit {
		moreWords, moreSemantic, _ := service.esCandidates(ctx, owner, query, 2*width, expandWords, expandSemantic, vector, false)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// An expanded query is the new full ranking for that route, not an appended page.
		if (expandWords && moreWords.err == nil) || (expandSemantic && moreSemantic.err == nil) {
			if expandWords && moreWords.err == nil {
				words = moreWords
			}
			if expandSemantic && moreSemantic.err == nil {
				semantic = moreSemantic
			}
			current, enabled, err = service.repo.currentSearchRows(ctx, owner, conversation, words.rows, semantic.rows)
			if err != nil || !enabled {
				return nil, err
			}
			validWords, validSemantic = validateSearchRows(words.rows, current), validateSearchRows(semantic.rows, current)
		}
	}
	return rankedMemoryHits(validWords, validSemantic, limit), nil
}
