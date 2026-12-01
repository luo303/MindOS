package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"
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

// VisibleMemoryVersions 只返回当前账号仍可用于模型上下文的记忆及版本。
func (service *Service) VisibleMemoryVersions(ctx context.Context, owner int64, ids []int64) (map[int64]int, error) {
	var current []searchRow
	if err := service.repo.db.WithContext(ctx).Raw(`SELECT m.id, m.version FROM memories m WHERE `+visibleMemorySQL+` AND m.id IN ?`, owner, ids).Scan(&current).Error; err != nil {
		return nil, err
	}
	versions := make(map[int64]int, len(current))
	for _, item := range current {
		versions[item.ID] = item.Version
	}
	return versions, nil
}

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
	if service.esRecall != nil {
		cancel()
		return service.searchES(ctx, owner, conversation, query, limit)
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
	current, enabled, err := service.repo.currentSearchRows(ctx, owner, conversation, words, semantic)
	if err != nil || !enabled {
		return nil, err
	}
	return rankedMemoryHits(validateSearchRows(words, current), validateSearchRows(semantic, current), limit), nil
}

func (repo *Repository) currentSearchRows(ctx context.Context, owner, conversation int64, groups ...[]searchRow) (map[int64]searchRow, bool, error) {
	ids := make([]int64, 0)
	seen := make(map[int64]bool)
	for _, group := range groups {
		for _, item := range group {
			if !seen[item.ID] {
				ids = append(ids, item.ID)
				seen[item.ID] = true
			}
		}
	}
	checkCtx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	var rows []searchRow
	var enabled bool
	err := repo.db.WithContext(checkCtx).Transaction(func(tx *gorm.DB) error {
		settings, err := readSettings(tx, owner, conversation)
		if err != nil {
			return err
		}
		enabled = settings.Mode != "off" && !settings.ConversationOff
		if !enabled || len(ids) == 0 {
			return nil
		}
		return tx.Raw(`SELECT m.id, m.version, m.value, m.category, m.scope FROM memories m WHERE `+visibleMemorySQL+` AND m.id IN ?`, owner, ids).Scan(&rows).Error
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	current := make(map[int64]searchRow, len(rows))
	for _, item := range rows {
		current[item.ID] = item
	}
	return current, enabled, err
}

func validateSearchRows(group []searchRow, current map[int64]searchRow) []searchRow {
	valid := make([]searchRow, 0, len(group))
	seen := make(map[int64]bool, len(group))
	for _, candidate := range group {
		item, ok := current[candidate.ID]
		if !ok || item.Version != candidate.Version || seen[item.ID] || !safeContent(item.Value) || !safeContent(item.Scope) {
			continue
		}
		seen[item.ID] = true
		valid = append(valid, item)
	}
	return valid
}

func rankedMemoryHits(words, semantic []searchRow, limit int) []agent.MemoryHit {
	selected := mergeSearchRows(words, semantic, limit)
	result := make([]agent.MemoryHit, 0, limit)
	remaining := searchTextBudget
	for _, item := range selected {
		text := clipped(item.Value, 240)
		length := utf8.RuneCountInString(text)
		if length > remaining {
			continue
		}
		remaining -= length
		result = append(result, agent.MemoryHit{ID: item.ID, Version: item.Version, Category: item.Category, Scope: item.Scope, Text: text})
	}
	return result
}
