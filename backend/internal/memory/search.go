package memory

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/pgvector/pgvector-go"
)

const searchWidth = 16

const searchTextBudget = 1600

type searchRow struct {
	ID          int64
	Version     int
	Value       string
	Category    string
	Scope       string
	Distance    float64
	closeVector bool
}

func mergeSearchRows(words, semantic []searchRow, limit int) []searchRow {
	type rankScore struct {
		row   searchRow
		score float64
	}
	scores := make(map[int64]rankScore, len(words)+len(semantic))
	for _, group := range [][]searchRow{words, semantic} {
		for index, item := range group {
			entry := scores[item.ID]
			item.closeVector = item.closeVector || entry.row.closeVector
			entry.row = item
			entry.score += 1 / float64(61+index)
			scores[item.ID] = entry
		}
	}
	ranked := make([]rankScore, 0, len(scores))
	for _, entry := range scores {
		ranked = append(ranked, entry)
	}
	sort.Slice(ranked, func(first, second int) bool {
		if ranked[first].score == ranked[second].score {
			return ranked[first].row.ID < ranked[second].row.ID
		}
		return ranked[first].score > ranked[second].score
	})
	output := make([]searchRow, 0, min(limit, len(ranked)))
	for _, entry := range ranked[:min(limit, len(ranked))] {
		output = append(output, entry.row)
	}
	return output
}

const visibleMemorySQL = `m.owner_id = ? AND m.status = 'active' AND (m.expires_at IS NULL OR m.expires_at > now())`

func (repo *Repository) findWords(ctx context.Context, owner int64, query string) ([]searchRow, error) {
	terms := searchTerms(query)
	words := make([]string, 0, len(terms))
	for term := range terms {
		words = append(words, term)
	}
	if len(words) == 0 {
		return nil, nil
	}
	sort.Strings(words)
	input, err := json.Marshal(words[:min(len(words), 64)])
	if err != nil {
		return nil, err
	}
	var result []searchRow
	err = repo.db.WithContext(ctx).Raw(`WITH terms AS (SELECT jsonb_array_elements_text(CAST(? AS jsonb)) AS word)
		SELECT m.id, m.version, m.value, m.category, m.scope FROM memories m
		JOIN terms ON strpos(lower(m.value || ' ' || m.scope), terms.word) > 0
		WHERE `+visibleMemorySQL+` GROUP BY m.id ORDER BY count(*) DESC, m.updated_at DESC, m.id DESC LIMIT ?`, string(input), owner, searchWidth).Scan(&result).Error
	return result, err
}

func (repo *Repository) findVectors(ctx context.Context, owner int64, modelKey string, vector []float32) ([]searchRow, error) {
	query := pgvector.NewVector(vector)
	var result []searchRow
	err := repo.db.WithContext(ctx).Raw(`SELECT m.id, m.version, m.value, m.category, m.scope, (v.embedding <=> CAST(? AS vector)) AS distance FROM memories m
		JOIN memory_vectors v ON v.owner_id = m.owner_id AND v.memory_id = m.id AND v.version = m.version
		WHERE `+visibleMemorySQL+` AND v.model_key = ? AND v.embedding IS NOT NULL AND (v.embedding <=> CAST(? AS vector)) <= 0.55
		ORDER BY distance, m.id LIMIT ?`, query, owner, modelKey, query, searchWidth).Scan(&result).Error
	for index := range result {
		result[index].closeVector = result[index].Distance <= 0.15
	}
	return result, err
}

// SearchMemories 只查当前租户生效的结构化记忆，不读会话历史或知识正文。
func (service *Service) SearchMemories(ctx context.Context, owner, conversation int64, query string, limit int) ([]agent.MemoryHit, error) {
	query = strings.TrimSpace(query)
	if owner <= 0 || conversation <= 0 || query == "" || utf8.RuneCountInString(query) > agent.MemoryQueryMaxRunes || !safeContent(query) || limit < 1 || limit > agent.MemorySearchMaxHits {
		return nil, ErrInvalid
	}
	queryCtx, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	settings, err := service.Settings(queryCtx, owner, conversation)
	if err != nil || settings.Mode == "off" || settings.ConversationOff {
		cancel()
		return nil, err
	}
	words, err := service.repo.findWords(queryCtx, owner, query)
	cancel()
	if err != nil {
		return nil, err
	}
	var semantic []searchRow
	if service.embedder != nil {
		vectorCtx, cancelVector := context.WithTimeout(ctx, 2*time.Second)
		vectors, _, vectorErr := service.embedder.Embed(vectorCtx, []string{query})
		cancelVector()
		if vectorErr == nil && len(vectors) == 1 && validMemoryVector(vectors[0]) {
			readCtx, cancelRead := context.WithTimeout(ctx, 500*time.Millisecond)
			semantic, _ = service.repo.findVectors(readCtx, owner, service.modelKey, vectors[0])
			cancelRead()
		}
	}
	checkCtx, cancelCheck := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancelCheck()
	settings, err = service.Settings(checkCtx, owner, conversation)
	if err != nil || settings.Mode == "off" || settings.ConversationOff {
		return nil, err
	}
	selected := mergeSearchRows(words, semantic, limit)
	ids := make([]int64, 0, len(selected))
	for _, item := range selected {
		ids = append(ids, item.ID)
	}
	result := make([]agent.MemoryHit, 0, limit)
	if len(ids) == 0 {
		return result, nil
	}
	var current []searchRow
	err = service.repo.db.WithContext(checkCtx).Raw(`SELECT m.id, m.version FROM memories m WHERE `+visibleMemorySQL+` AND m.id IN ?`, owner, ids).Scan(&current).Error
	if err != nil {
		return nil, err
	}
	versions := make(map[int64]int, len(current))
	for _, item := range current {
		versions[item.ID] = item.Version
	}
	remaining := searchTextBudget
	for _, item := range selected {
		if versions[item.ID] != item.Version || !safeContent(item.Value) || !safeContent(item.Scope) {
			continue
		}
		text := clipped(item.Value, 240)
		length := utf8.RuneCountInString(text)
		if length > remaining {
			continue
		}
		remaining -= length
		result = append(result, agent.MemoryHit{ID: item.ID, Category: item.Category, Scope: item.Scope, Text: text})
	}
	return result, nil
}

// AuditMemorySearch 仅记录工具状态与结果数，不保存私密查询或命中的正文。
func (service *Service) AuditMemorySearch(ctx context.Context, owner, conversation int64, checkpoint, outcome string, count int) error {
	return service.repo.db.WithContext(ctx).Exec(`INSERT INTO tool_audits(owner_id, conversation_id, checkpoint_id, tool_name, outcome, result_count)
		VALUES (?, ?, ?, 'search_memory', ?, ?)`, owner, conversation, checkpoint, outcome, count).Error
}
