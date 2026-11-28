package memory

import (
	"context"
	"time"
)

const extractionRelatedLimit = 24

func (service *Service) extractionMatches(ctx context.Context, owner int64, queries []string) ([][]searchRow, error) {
	groups := make([][]searchRow, len(queries))
	var vectors [][]float32
	if service.embedder != nil && len(queries) > 0 {
		vectorCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		var err error
		vectors, _, err = service.embedder.Embed(vectorCtx, queries)
		cancel()
		if err != nil || len(vectors) != len(queries) {
			vectors = nil
		}
	}
	for index, query := range queries {
		words, err := service.repo.findWords(ctx, owner, query)
		if err != nil {
			return nil, err
		}
		var semantic []searchRow
		if vectors != nil && validMemoryVector(vectors[index]) {
			vectorCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			semantic, _ = service.repo.findVectors(vectorCtx, owner, service.modelKey, vectors[index])
			cancel()
		}
		groups[index] = mergeSearchRows(words, semantic, searchWidth)
	}
	return groups, nil
}

func extractionContext(groups [][]searchRow, limit int) []Memory {
	items := make([]Memory, 0, limit)
	seen := make(map[int64]bool, limit)
	for rank := range searchWidth {
		for _, group := range groups {
			if rank >= len(group) || len(items) >= limit {
				continue
			}
			row := group[rank]
			if seen[row.ID] || !safeContent(row.Value) || !safeContent(row.Scope) {
				continue
			}
			seen[row.ID] = true
			items = append(items, Memory{ID: row.ID, Version: row.Version, Value: row.Value, Status: active,
				Metadata: Metadata{Category: row.Category, Scope: row.Scope}})
		}
	}
	return items
}

func (service *Service) reviewNewMemories(ctx context.Context, owner int64, turns []batchTurn, proposals map[int64][]openProposal) (map[string]bool, error) {
	var queries []string
	var candidates []Candidate
	for _, turn := range turns {
		for _, proposal := range proposals[turn.MessageID] {
			if proposal.Action == "create" && proposal.autoEligible() {
				candidates = append(candidates, proposal.Candidate)
				queries = append(queries, proposal.Value+" "+proposal.Scope)
			}
		}
	}
	groups, err := service.extractionMatches(ctx, owner, queries)
	if err != nil {
		return nil, err
	}
	duplicates := make(map[string]bool)
	for index, group := range groups {
		candidate := candidates[index]
		for _, row := range group {
			if row.closeVector && row.Category == candidate.Category && row.Value != candidate.Value {
				duplicates[candidate.Key] = true
			}
		}
		if possibleOverlap(candidate, extractionContext([][]searchRow{group}, searchWidth)) {
			duplicates[candidate.Key] = true
		}
	}
	return duplicates, nil
}
