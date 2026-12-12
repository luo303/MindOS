package stats

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/migrate"
	"github.com/luo303/mindos/backend/internal/testsupport"
	"github.com/luo303/mindos/backend/migrations"
)

// 这些用例验证统计 SQL 的三件核心事情：
//   - 空账号不会因为聚合出 NULL 而报错；
//   - 每个查询都按 owner_id 隔离；
//   - 时间窗口、去重与活动流 limit 的行为符合前端约定。
//
// 运行方式（先启动 compose）：
//
//	MINDOS_TEST_DSN="host=localhost port=5432 user=mindos password=mindos_dev_password dbname=postgres sslmode=disable" \
//	go test -count=1 ./internal/stats/
func setupStatsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testsupport.NewDatabase(t, "stats")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := migrate.New(db, migrations.FS).Up(ctx); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	return testsupport.NewGorm(t, db)
}

func mustExec(t *testing.T, db *gorm.DB, query string, args ...any) {
	t.Helper()
	if err := db.Exec(query, args...).Error; err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func insertDocument(t *testing.T, db *gorm.DB, ownerID int64, seed int, title, status, collection string, ageDays int) {
	t.Helper()
	mustExec(t, db, `
		INSERT INTO documents (owner_id, title, source_type, mime, content_hash, status, collection, created_at)
		VALUES (?, ?, 'note', 'text/markdown', ?, ?, NULLIF(?, ''), now() - make_interval(days => ?))
	`, ownerID, title, fmt.Sprintf("%064x", seed), status, collection, ageDays)
}

func insertConversation(t *testing.T, db *gorm.DB, ownerID int64, title string, ageDays int) int64 {
	t.Helper()
	var id int64
	err := db.Raw(`
		INSERT INTO conversations (owner_id, title, created_at, updated_at)
		VALUES (?, ?, now() - make_interval(days => ?), now() - make_interval(days => ?))
		RETURNING id
	`, ownerID, title, ageDays, ageDays).Scan(&id).Error
	if err != nil {
		t.Fatalf("insert conversation: %v", err)
	}
	return id
}

func insertMessage(t *testing.T, db *gorm.DB, ownerID, conversationID int64) int64 {
	t.Helper()
	var id int64
	err := db.Raw(`
		INSERT INTO messages (conversation_id, owner_id, role, content, seq)
		VALUES (?, ?, 'user', '问题', 1)
		RETURNING id
	`, conversationID, ownerID).Scan(&id).Error
	if err != nil {
		t.Fatalf("insert message: %v", err)
	}
	return id
}

func insertMemory(t *testing.T, db *gorm.DB, ownerID int64, key, value, source string) {
	t.Helper()
	var id int64
	err := db.Raw(`
		INSERT INTO memories (owner_id, key, value, status, version, updated_at)
		VALUES (?, ?, ?, 'active', 1, now())
		RETURNING id
	`, ownerID, key, value).Scan(&id).Error
	if err != nil {
		t.Fatalf("insert memory: %v", err)
	}
	mustExec(t, db, `
		INSERT INTO memory_versions (owner_id, memory_id, version, value, status, source, created_at)
		VALUES (?, ?, 1, ?, 'active', ?, now())
	`, ownerID, id, value, source)
}

func insertQARun(t *testing.T, db *gorm.DB, ownerID int64, verdict string, latency, promptTokens, completionTokens, ageDays int) {
	t.Helper()
	mustExec(t, db, `
		INSERT INTO qa_runs (owner_id, question, verdict, latency_ms, prompt_tokens, completion_tokens, created_at)
		VALUES (?, '测试问题', ?, ?, ?, ?, now() - make_interval(days => ?))
	`, ownerID, verdict, latency, promptTokens, completionTokens, ageDays)
}

// 新账号没有任何业务数据：聚合里的除法和 FILTER 会产生 NULL，
// 这里要求所有入口都能正常返回零值，而不是扫描错误。
func TestEmptyOwnerReturnsZeroesIntegration(t *testing.T) {
	db := setupStatsDB(t)
	owner := testsupport.NewUser(t, db, "stats-empty@example.com")
	repo := NewRepository(db)
	ctx := context.Background()

	overview, err := repo.Overview(ctx, owner)
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	if len(overview.Documents.Trend14d) != 14 {
		t.Errorf("trend length = %d, want 14", len(overview.Documents.Trend14d))
	}
	for i, v := range overview.Documents.Trend14d {
		if v != 0 {
			t.Errorf("trend[%d] = %d, want 0", i, v)
		}
	}
	if overview.QA.AnsweredRatio != 0 {
		t.Errorf("answered ratio = %v, want 0", overview.QA.AnsweredRatio)
	}
	if overview.Memories.AutoRatio != 0 {
		t.Errorf("auto ratio = %v, want 0", overview.Memories.AutoRatio)
	}

	knowledge, err := repo.Knowledge(ctx, owner)
	if err != nil {
		t.Fatalf("knowledge: %v", err)
	}
	if knowledge.EmbeddingCoverage != 0 || knowledge.TotalChunks != 0 {
		t.Errorf("knowledge = %+v, want zero coverage/chunks", knowledge)
	}
	if knowledge.ByCollection == nil || knowledge.ByTag == nil || knowledge.ChunkTokenHistogram == nil {
		t.Errorf("knowledge arrays must be empty slices, not nil: %+v", knowledge)
	}

	memory, err := repo.Memory(ctx, owner)
	if err != nil {
		t.Fatalf("memory: %v", err)
	}
	if memory.PendingCandidates != 0 || len(memory.ByCategory) != 0 {
		t.Errorf("memory = %+v, want empty detail", memory)
	}
	if memory.ByCategory == nil || memory.BySourceWeekly == nil {
		t.Errorf("memory arrays must be empty slices, not nil: %+v", memory)
	}

	points, err := repo.QASeries(ctx, owner, 14)
	if err != nil {
		t.Fatalf("qa series: %v", err)
	}
	if len(points) != 14 {
		t.Fatalf("qa series length = %d, want 14 zero-filled days", len(points))
	}
	for _, point := range points {
		if point.Answered != 0 || point.Refused != 0 || point.Ungrounded != 0 || point.Tokens != 0 {
			t.Errorf("qa point = %+v, want zero counts", point)
		}
	}

	items, err := repo.Activity(ctx, owner, 50)
	if err != nil {
		t.Fatalf("activity: %v", err)
	}
	if len(items) != 0 {
		t.Errorf("activity = %+v, want empty", items)
	}
}

func TestAggregatesAreOwnerScopedIntegration(t *testing.T) {
	db := setupStatsDB(t)
	mine := testsupport.NewUser(t, db, "stats-mine@example.com")
	other := testsupport.NewUser(t, db, "stats-other@example.com")
	repo := NewRepository(db)
	ctx := context.Background()

	// 我的文档：两篇就绪、一篇失败；一篇在 14 天窗口内 30 天前之外。
	insertDocument(t, db, mine, 1, "我的笔记一", "ready", "项目", 0)
	insertDocument(t, db, mine, 2, "我的笔记二", "ready", "项目", 1)
	insertDocument(t, db, mine, 3, "失败的笔记", "failed", "", 0)
	insertDocument(t, db, mine, 4, "很久以前的笔记", "ready", "归档", 30)
	insertDocument(t, db, other, 5, "别人的笔记", "ready", "别人的分类", 0)

	mustExec(t, db, `INSERT INTO todos (owner_id, title, status) VALUES (?, '待处理', 'open')`, mine)
	mustExec(t, db, `INSERT INTO todos (owner_id, title, status) VALUES (?, '进行中', 'in_progress')`, mine)
	mustExec(t, db, `INSERT INTO todos (owner_id, title, status, completed_at) VALUES (?, '今天完成', 'done', now())`, mine)
	mustExec(t, db, `INSERT INTO todos (owner_id, title, status) VALUES (?, '别人的待办', 'open')`, other)

	myConversation := insertConversation(t, db, mine, "我的会话", 0)
	insertConversation(t, db, mine, "旧会话", 30)
	insertConversation(t, db, other, "别人的会话", 0)

	insertQARun(t, db, mine, "answered", 1000, 10, 5, 0)
	insertQARun(t, db, mine, "refused", 500, 0, 0, 0)
	insertQARun(t, db, mine, "ungrounded", 0, 0, 0, 0)
	insertQARun(t, db, mine, "answered", 9000, 999, 999, 30) // 窗外
	insertQARun(t, db, other, "answered", 100, 1, 1, 0)

	insertMemory(t, db, mine, "answer_language", "中文回答", "chat")
	insertMemory(t, db, mine, "answer_detail", "详细回答", "manual")
	insertMemory(t, db, other, "answer_language", "别人的记忆", "chat")

	messageID := insertMessage(t, db, mine, myConversation)
	mustExec(t, db, `
		INSERT INTO memory_candidates (owner_id, message_id, conversation_id, key, value, evidence, base_version)
		VALUES (?, ?, ?, 'answer_language', '中文', '用户明确要求', 0)
	`, mine, messageID, myConversation)

	overview, err := repo.Overview(ctx, mine)
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	if overview.Documents.Total != 4 || overview.Documents.Ready != 3 || overview.Documents.Failed != 1 {
		t.Errorf("documents = %+v, want 4 total / 3 ready / 1 failed", overview.Documents)
	}
	var trendSum int64
	for _, v := range overview.Documents.Trend14d {
		trendSum += v
	}
	if trendSum != 3 {
		t.Errorf("trend sum = %d, want 3 (30 天前的文档不计入)", trendSum)
	}
	if overview.Todos.Open != 1 || overview.Todos.InProgress != 1 || overview.Todos.DoneToday != 1 || overview.Todos.Total != 3 {
		t.Errorf("todos = %+v, want 1/1/1 of 3", overview.Todos)
	}
	if overview.Memories.Total != 2 || overview.Memories.PendingCandidates != 1 {
		t.Errorf("memories = %+v, want 2 total / 1 pending", overview.Memories)
	}
	if math.Abs(overview.Memories.AutoRatio-0.5) > 1e-9 {
		t.Errorf("auto ratio = %v, want 0.5", overview.Memories.AutoRatio)
	}
	if overview.Conversations.Total != 2 || overview.Conversations.Today != 1 {
		t.Errorf("conversations = %+v, want 2 total / 1 today", overview.Conversations)
	}
	if overview.QA.Total14d != 3 {
		t.Errorf("qa total = %d, want 3", overview.QA.Total14d)
	}
	if math.Abs(overview.QA.AnsweredRatio-1.0/3.0) > 1e-9 {
		t.Errorf("answered ratio = %v, want 1/3", overview.QA.AnsweredRatio)
	}
	if overview.QA.AvgLatencyMs != 500 {
		t.Errorf("avg latency = %d, want 500", overview.QA.AvgLatencyMs)
	}

	points, err := repo.QASeries(ctx, mine, 14)
	if err != nil {
		t.Fatalf("qa series: %v", err)
	}
	if len(points) != 14 {
		t.Fatalf("qa series length = %d, want 14 continuous days", len(points))
	}
	for _, point := range points[:13] {
		if point.Answered != 0 || point.Refused != 0 || point.Ungrounded != 0 {
			t.Errorf("past point = %+v, want zero counts", point)
		}
	}
	today := points[13]
	if today.Answered != 1 || today.Refused != 1 || today.Ungrounded != 1 {
		t.Errorf("today point = %+v, want 1/1/1", today)
	}
	if today.AvgLatencyMs != 500 || today.Tokens != 15 {
		t.Errorf("today latency/tokens = %d/%d, want 500/15", today.AvgLatencyMs, today.Tokens)
	}

	knowledge, err := repo.Knowledge(ctx, mine)
	if err != nil {
		t.Fatalf("knowledge: %v", err)
	}
	if len(knowledge.ByCollection) != 3 {
		t.Errorf("collections = %+v, want 项目 + 未分类 + 归档（不含别人的分类）", knowledge.ByCollection)
	}
	for _, item := range knowledge.ByCollection {
		if strings.Contains(item.Name, "别人") {
			t.Errorf("collection %q leaked from another owner", item.Name)
		}
	}
	if knowledge.EmbeddingCoverage != 0 || knowledge.TotalChunks != 0 {
		t.Errorf("knowledge = %+v, want zero chunks", knowledge)
	}

	memory, err := repo.Memory(ctx, mine)
	if err != nil {
		t.Fatalf("memory: %v", err)
	}
	if memory.PendingCandidates != 1 {
		t.Errorf("pending candidates = %d, want 1", memory.PendingCandidates)
	}
	if len(memory.ByCategory) != 1 || memory.ByCategory[0].Count != 2 {
		t.Errorf("categories = %+v, want one category with 2 memories", memory.ByCategory)
	}
	if len(memory.BySourceWeekly) != 1 || memory.BySourceWeekly[0].Chat != 1 || memory.BySourceWeekly[0].Manual != 1 {
		t.Errorf("weekly sources = %+v, want chat=1 manual=1", memory.BySourceWeekly)
	}

	items, err := repo.Activity(ctx, mine, 50)
	if err != nil {
		t.Fatalf("activity: %v", err)
	}
	if len(items) != 9 {
		t.Fatalf("activity length = %d, want 9 (4 docs + 2 memories + 1 todo + 2 conversations, own only)", len(items))
	}
	for _, item := range items {
		if strings.Contains(item.Title, "别人") {
			t.Errorf("activity item %+v leaked from another owner", item)
		}
		if item.At.IsZero() {
			t.Errorf("activity item %+v has zero timestamp", item)
		}
	}

	limited, err := repo.Activity(ctx, mine, 3)
	if err != nil {
		t.Fatalf("activity limit: %v", err)
	}
	if len(limited) != 3 {
		t.Errorf("activity limit length = %d, want 3", len(limited))
	}
}
