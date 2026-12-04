package agent

import (
	"context"
	"errors"
	"strings"
)

const (
	// snippetRunes 限制给模型的片段长度，兼容切分粒度更大的旧分块。
	snippetRunes = 600

	maxToolLimit = 10
)

type searchInput struct {
	Query string `json:"query"`
	Limit int    `json:"limit,omitempty"`
}

// searchOutput 提供引用编号与片段内容。
type searchOutput struct {
	N       int    `json:"n"`
	Title   string `json:"title"`
	Section int    `json:"section"`
	Content string `json:"content"`
}

func searchKnowledge(ctx context.Context, in searchInput, retriever Retriever, ownerID int64, registry *Registry, maxResults int, onHits func([]Numbered)) ([]searchOutput, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return nil, errors.New("query is required")
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 5
	}
	limit = min(limit, maxResults, maxToolLimit)

	hits, err := retriever.Search(ctx, ownerID, query, limit)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return []searchOutput{}, nil
	}

	numbered := registry.Register(hits)
	if onHits != nil {
		onHits(numbered)
	}
	out := make([]searchOutput, 0, len(numbered))
	for _, item := range numbered {
		out = append(out, searchOutput{
			N:       item.N,
			Title:   item.Title,
			Section: item.Seq,
			Content: truncateRunes(item.Content, snippetRunes),
		})
	}
	return out, nil
}

func truncateRunes(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit]) + "…"
}
