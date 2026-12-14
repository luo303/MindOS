// Package stats 提供跨模块的聚合统计接口，为前端工作台与图表服务。
//
// 设计原则：
//   - 只读，不写任何业务表。
//   - 按 owner_id 隔离，不泄漏其他账号的数据。
//   - 聚合在 SQL 层完成，避免把大量行拉到 Go 里再算。
package stats

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// Repository 执行统计查询。
type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

// OverviewStats 是工作台首屏的聚合数据。
type OverviewStats struct {
	Documents     DocumentStats     `json:"documents"`
	Todos         TodoStats         `json:"todos"`
	Memories      MemoryStats       `json:"memories"`
	Conversations ConversationStats `json:"conversations"`
	QA            QAStats           `json:"qa"`
}

type DocumentStats struct {
	Total    int64   `json:"total"`
	Ready    int64   `json:"ready"`
	Pending  int64   `json:"pending"`
	Failed   int64   `json:"failed"`
	Trend14d []int64 `json:"trend_14d"` // 最近 14 天每天新增文档数
}

type TodoStats struct {
	Open       int64 `json:"open"`
	InProgress int64 `json:"in_progress"`
	DoneToday  int64 `json:"done_today"`
	Total      int64 `json:"total"`
}

type MemoryStats struct {
	Total             int64   `json:"total"`
	PendingCandidates int64   `json:"pending_candidates"`
	AutoRatio         float64 `json:"auto_ratio"` // chat 来源占比
}

type ConversationStats struct {
	Total int64 `json:"total"`
	Today int64 `json:"today"`
}

type QAStats struct {
	Total14d      int64   `json:"total_14d"`
	AnsweredRatio float64 `json:"answered_ratio"`
	AvgLatencyMs  int64   `json:"avg_latency_ms"`
}

// Overview 返回工作台聚合统计。
func (r *Repository) Overview(ctx context.Context, ownerID int64) (*OverviewStats, error) {
	stats := &OverviewStats{}

	// 文档统计
	if err := r.db.WithContext(ctx).Raw(`
		SELECT
			COUNT(*) AS total,
			COUNT(*) FILTER (WHERE status = 'ready') AS ready,
			COUNT(*) FILTER (WHERE status IN ('pending', 'parsing', 'indexing')) AS pending,
			COUNT(*) FILTER (WHERE status = 'failed') AS failed
		FROM documents
		WHERE owner_id = ?
	`, ownerID).Scan(&stats.Documents).Error; err != nil {
		return nil, err
	}

	// 文档 14 天趋势。天数差交给数据库算，避免进程时区与 DB 会话时区
	// 不一致时把今天的数据挪到相邻的柱子上。
	var docTrend []struct {
		DaysAgo int64
		Count   int64
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT
			(CURRENT_DATE - DATE(created_at)) AS days_ago,
			COUNT(*) AS count
		FROM documents
		WHERE owner_id = ? AND created_at >= CURRENT_DATE - INTERVAL '14 days'
		GROUP BY DATE(created_at)
	`, ownerID).Scan(&docTrend).Error; err != nil {
		return nil, err
	}
	stats.Documents.Trend14d = make([]int64, 14)
	for _, row := range docTrend {
		if row.DaysAgo >= 0 && row.DaysAgo < 14 {
			stats.Documents.Trend14d[13-row.DaysAgo] = row.Count
		}
	}

	// 待办统计
	if err := r.db.WithContext(ctx).Raw(`
		SELECT
			COUNT(*) FILTER (WHERE status = 'open') AS open,
			COUNT(*) FILTER (WHERE status = 'in_progress') AS in_progress,
			COUNT(*) FILTER (WHERE status = 'done' AND DATE(completed_at) = CURRENT_DATE) AS done_today,
			COUNT(*) AS total
		FROM todos
		WHERE owner_id = ? AND deleted_at IS NULL
	`, ownerID).Scan(&stats.Todos).Error; err != nil {
		return nil, err
	}

	// 记忆统计
	if err := r.db.WithContext(ctx).Raw(`
		SELECT
			COUNT(*) AS total,
			COALESCE(COUNT(*) FILTER (WHERE source = 'chat') * 1.0 / NULLIF(COUNT(*), 0), 0) AS auto_ratio
		FROM (
			SELECT DISTINCT ON (m.id) m.id, v.source
			FROM memories m
			JOIN memory_versions v ON v.memory_id = m.id AND v.owner_id = m.owner_id
			WHERE m.owner_id = ? AND m.status = 'active'
			ORDER BY m.id, v.version DESC
		) AS latest_memories
	`, ownerID).Scan(&stats.Memories).Error; err != nil {
		return nil, err
	}

	// 待确认候选
	var pendingCandidates int64
	if err := r.db.WithContext(ctx).Raw(`
		SELECT COUNT(*) FROM memory_candidates
		WHERE owner_id = ? AND status = 'pending'
	`, ownerID).Scan(&pendingCandidates).Error; err != nil {
		return nil, err
	}
	stats.Memories.PendingCandidates = pendingCandidates

	// 会话统计
	if err := r.db.WithContext(ctx).Raw(`
		SELECT
			COUNT(*) AS total,
			COUNT(*) FILTER (WHERE DATE(created_at) = CURRENT_DATE) AS today
		FROM conversations
		WHERE owner_id = ?
	`, ownerID).Scan(&stats.Conversations).Error; err != nil {
		return nil, err
	}

	// 问答统计（最近 14 天）。
	// 列名写 total14d 而不是 total_14d：GORM 把字段 Total14d 映射成 total14d，
	// 数字前不会插下划线，别名对不上时该字段会静默保持零值。
	if err := r.db.WithContext(ctx).Raw(`
		SELECT
			COUNT(*) AS total14d,
			COALESCE(COUNT(*) FILTER (WHERE verdict = 'answered') * 1.0 / NULLIF(COUNT(*), 0), 0) AS answered_ratio,
			COALESCE(AVG(latency_ms), 0)::bigint AS avg_latency_ms
		FROM qa_runs
		WHERE owner_id = ? AND created_at >= CURRENT_DATE - INTERVAL '14 days'
	`, ownerID).Scan(&stats.QA).Error; err != nil {
		return nil, err
	}

	return stats, nil
}

// QASeriesPoint 是问答质量时间序列的一个点。
type QASeriesPoint struct {
	Date         string `json:"date"`
	Answered     int64  `json:"answered"`
	Refused      int64  `json:"refused"`
	Ungrounded   int64  `json:"ungrounded"`
	AvgLatencyMs int64  `json:"avg_latency_ms"`
	Tokens       int64  `json:"tokens"`
}

// QASeries 返回最近 N 天的问答质量时间序列。
//
// 用 generate_series 补齐没有问答的日期：图表需要连续时间轴，
// 跳过空日会让两根相邻的柱子看起来像"同一天发生了两次"。
func (r *Repository) QASeries(ctx context.Context, ownerID int64, days int) ([]QASeriesPoint, error) {
	var points []QASeriesPoint
	err := r.db.WithContext(ctx).Raw(`
		WITH days AS (
			SELECT d::date AS day
			FROM generate_series(
				CURRENT_DATE - (?::int - 1) * INTERVAL '1 day',
				CURRENT_DATE,
				INTERVAL '1 day'
			) AS d
		)
		SELECT
			TO_CHAR(days.day, 'YYYY-MM-DD') AS date,
			COUNT(qa_runs.id) FILTER (WHERE qa_runs.verdict = 'answered') AS answered,
			COUNT(qa_runs.id) FILTER (WHERE qa_runs.verdict = 'refused') AS refused,
			COUNT(qa_runs.id) FILTER (WHERE qa_runs.verdict = 'ungrounded') AS ungrounded,
			COALESCE(AVG(qa_runs.latency_ms), 0)::bigint AS avg_latency_ms,
			COALESCE(SUM(qa_runs.prompt_tokens + qa_runs.completion_tokens), 0) AS tokens
		FROM days
		LEFT JOIN qa_runs
			ON qa_runs.owner_id = ? AND DATE(qa_runs.created_at) = days.day
		GROUP BY days.day
		ORDER BY days.day
	`, days, ownerID).Scan(&points).Error
	return points, err
}

// KnowledgeStats 是知识库的聚合统计。
type KnowledgeStats struct {
	ByCollection        []CollectionCount `json:"by_collection"`
	ByTag               []TagCount        `json:"by_tag"`
	EmbeddingCoverage   float64           `json:"embedding_coverage"`
	TotalChunks         int64             `json:"total_chunks"`
	ChunkTokenHistogram []TokenRange      `json:"chunk_token_histogram"`
}

type CollectionCount struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type TagCount struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type TokenRange struct {
	Range string `json:"range"`
	Count int64  `json:"count"`
}

// Knowledge 返回知识库统计。
func (r *Repository) Knowledge(ctx context.Context, ownerID int64) (*KnowledgeStats, error) {
	stats := &KnowledgeStats{}

	// 按 collection 分布
	if err := r.db.WithContext(ctx).Raw(`
		SELECT COALESCE(NULLIF(collection, ''), '未分类') AS name, COUNT(*) AS count
		FROM documents
		WHERE owner_id = ?
		GROUP BY collection
		ORDER BY count DESC
		LIMIT 10
	`, ownerID).Scan(&stats.ByCollection).Error; err != nil {
		return nil, err
	}

	// 按 tag 分布
	if err := r.db.WithContext(ctx).Raw(`
		SELECT tag AS name, COUNT(*) AS count
		FROM documents, unnest(tags) AS tag
		WHERE owner_id = ?
		GROUP BY tag
		ORDER BY count DESC
		LIMIT 20
	`, ownerID).Scan(&stats.ByTag).Error; err != nil {
		return nil, err
	}

	// 向量覆盖率与总分块数。
	// 必须扫描到只含标量的临时结构：直接 Scan(&stats) 时，GORM 会把
	// ByCollection / ByTag 这类切片字段当成关联关系并报错。
	var coverage struct {
		EmbeddingCoverage float64
		TotalChunks       int64
	}
	if err := r.db.WithContext(ctx).Raw(`
		SELECT
			COALESCE(COUNT(*) FILTER (WHERE embedding IS NOT NULL) * 1.0 / NULLIF(COUNT(*), 0), 0) AS embedding_coverage,
			COUNT(*) AS total_chunks
		FROM document_chunks dc
		JOIN documents d ON d.id = dc.document_id
		WHERE d.owner_id = ?
	`, ownerID).Scan(&coverage).Error; err != nil {
		return nil, err
	}
	stats.EmbeddingCoverage = coverage.EmbeddingCoverage
	stats.TotalChunks = coverage.TotalChunks

	// 分块 token 分布直方图
	if err := r.db.WithContext(ctx).Raw(`
		SELECT
			CASE
				WHEN token_count < 200 THEN '0-200'
				WHEN token_count < 400 THEN '200-400'
				WHEN token_count < 600 THEN '400-600'
				WHEN token_count < 800 THEN '600-800'
				ELSE '800+'
			END AS range,
			COUNT(*) AS count
		FROM document_chunks dc
		JOIN documents d ON d.id = dc.document_id
		WHERE d.owner_id = ?
		GROUP BY range
		ORDER BY range
	`, ownerID).Scan(&stats.ChunkTokenHistogram).Error; err != nil {
		return nil, err
	}

	// JSON 契约里这些字段是数组，不是 null；空结果也要返回 []。
	if stats.ByCollection == nil {
		stats.ByCollection = []CollectionCount{}
	}
	if stats.ByTag == nil {
		stats.ByTag = []TagCount{}
	}
	if stats.ChunkTokenHistogram == nil {
		stats.ChunkTokenHistogram = []TokenRange{}
	}
	return stats, nil
}

// MemoryStatsDetail 是记忆模块的详细统计。
type MemoryStatsDetail struct {
	ByCategory        []CategoryCount `json:"by_category"`
	BySourceWeekly    []SourceWeek    `json:"by_source_weekly"`
	PendingCandidates int64           `json:"pending_candidates"`
}

type CategoryCount struct {
	Category string `json:"category"`
	Count    int64  `json:"count"`
}

type SourceWeek struct {
	Week   string `json:"week"`
	Chat   int64  `json:"chat"`
	Manual int64  `json:"manual"`
}

// Memory 返回记忆统计。
func (r *Repository) Memory(ctx context.Context, ownerID int64) (*MemoryStatsDetail, error) {
	stats := &MemoryStatsDetail{}

	// 按 category 分布
	if err := r.db.WithContext(ctx).Raw(`
		SELECT category, COUNT(*) AS count
		FROM memories
		WHERE owner_id = ? AND status = 'active'
		GROUP BY category
		ORDER BY count DESC
	`, ownerID).Scan(&stats.ByCategory).Error; err != nil {
		return nil, err
	}

	// 按周统计来源
	if err := r.db.WithContext(ctx).Raw(`
		SELECT
			TO_CHAR(DATE_TRUNC('week', created_at), 'YYYY-"W"IW') AS week,
			COUNT(*) FILTER (WHERE source = 'chat') AS chat,
			COUNT(*) FILTER (WHERE source = 'manual') AS manual
		FROM memory_versions
		WHERE owner_id = ? AND created_at >= CURRENT_DATE - INTERVAL '8 weeks'
		GROUP BY week
		ORDER BY week
	`, ownerID).Scan(&stats.BySourceWeekly).Error; err != nil {
		return nil, err
	}

	// 待确认候选
	if err := r.db.WithContext(ctx).Raw(`
		SELECT COUNT(*) FROM memory_candidates
		WHERE owner_id = ? AND status = 'pending'
	`, ownerID).Scan(&stats.PendingCandidates).Error; err != nil {
		return nil, err
	}

	if stats.ByCategory == nil {
		stats.ByCategory = []CategoryCount{}
	}
	if stats.BySourceWeekly == nil {
		stats.BySourceWeekly = []SourceWeek{}
	}
	return stats, nil
}

// ActivityItem 是活动流的一条记录。
type ActivityItem struct {
	Type  string    `json:"type"` // document_imported | memory_created | todo_completed | conversation_started
	Title string    `json:"title"`
	At    time.Time `json:"at"`
	Link  string    `json:"link"`
}

// Activity 返回最近的活动流（跨模块统一事件）。
func (r *Repository) Activity(ctx context.Context, ownerID int64, limit int) ([]ActivityItem, error) {
	var items []ActivityItem
	err := r.db.WithContext(ctx).Raw(`
		SELECT type, title, at, link
		FROM (
			SELECT
				'document_imported' AS type,
				'导入了《' || title || '》' AS title,
				created_at AS at,
				concat(?::text, id) AS link
			FROM documents
			WHERE owner_id = ?
			UNION ALL
			SELECT
				'memory_created' AS type,
				'记住了：' || LEFT(value, 30) AS title,
				created_at AS at,
				'/memory' AS link
			FROM memory_versions
			WHERE owner_id = ? AND version = 1
			UNION ALL
			SELECT
				'todo_completed' AS type,
				'完成了「' || title || '」' AS title,
				completed_at AS at,
				'/tasks' AS link
			FROM todos
			WHERE owner_id = ? AND status = 'done' AND completed_at IS NOT NULL AND deleted_at IS NULL
			UNION ALL
			SELECT
				'conversation_started' AS type,
				'开始了对话：' || LEFT(title, 30) AS title,
				created_at AS at,
				concat(?::text, id) AS link
			FROM conversations
			WHERE owner_id = ?
		) AS activities
		ORDER BY at DESC
		LIMIT ?
	`, "/knowledge?doc=", ownerID, ownerID, ownerID, "/chat?conversation=", ownerID, limit).Scan(&items).Error
	if items == nil {
		items = []ActivityItem{}
	}
	return items, err
}
