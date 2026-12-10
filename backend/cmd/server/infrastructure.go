package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/config"
	"github.com/luo303/mindos/backend/internal/knowledge"
	"github.com/luo303/mindos/backend/internal/memory"
	"github.com/luo303/mindos/backend/internal/migrate"
	"github.com/luo303/mindos/backend/internal/platform"
	"github.com/luo303/mindos/backend/migrations"
)

type searchIndexes struct {
	client    *elasticsearch.Client
	documents *knowledge.SearchIndexer
	memories  *memory.Index
}

func newSearchIndexes(ctx context.Context, cfg config.ElasticConfig, db *gorm.DB, log *zap.Logger) (searchIndexes, error) {
	if !cfg.Enabled() {
		log.Info("search backend: native postgres")
		return searchIndexes{}, nil
	}

	client, err := platform.NewElasticsearch(ctx, cfg)
	if err != nil {
		return searchIndexes{}, err
	}
	if err := knowledge.EnsureSearchIndexes(ctx, client, cfg.IndexPrefix); err != nil {
		return searchIndexes{}, err
	}
	documents := knowledge.NewSearchIndexer(db, client, cfg.IndexPrefix, log.Named("search"))
	memories := memory.NewIndex(client, cfg.IndexPrefix)
	if err := memories.Ensure(ctx); err != nil {
		return searchIndexes{}, err
	}
	log.Info("elasticsearch ready", zap.Strings("urls", cfg.URLs), zap.String("prefix", cfg.IndexPrefix))
	return searchIndexes{client: client, documents: documents, memories: memories}, nil
}

func checkDatabaseSchema(ctx context.Context, db *gorm.DB, log *zap.Logger, needsOAuthSchema bool) (*migrate.Runner, error) {
	// server 不执行迁移，只确认版本和旧审批写入保护已就绪。
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get sql.DB: %w", err)
	}
	runner := migrate.New(sqlDB, migrations.FS)
	versionCtx, cancelVersion := context.WithTimeout(ctx, 5*time.Second)
	st, err := runner.Version(versionCtx)
	if err == nil {
		err = verifyAgentSchema(versionCtx, sqlDB, st)
	}
	cancelVersion()
	if err != nil {
		return nil, fmt.Errorf("check agent schema: %w", err)
	}
	if st.Version < 33 {
		return nil, fmt.Errorf("outbox and knowledge sync need migration 0033 or later (database version %d)", st.Version)
	}
	if needsOAuthSchema && st.Version < 37 {
		return nil, fmt.Errorf("MCP and GitHub login need migration 0037 (database version %d); run go run ./cmd/migrate up", st.Version)
	}
	if st.Version < 38 {
		return nil, fmt.Errorf("chat model context windows need migration 0038 (database version %d); run go run ./cmd/migrate up", st.Version)
	}
	if st.Version < 40 {
		return nil, fmt.Errorf("independent GitHub accounts need migration 0040 (database version %d); run go run ./cmd/migrate up", st.Version)
	}
	log.Info("migration status", zap.Int("version", st.Version), zap.Bool("dirty", st.Dirty))
	return runner, nil
}

func verifyAgentSchema(ctx context.Context, db *sql.DB, status migrate.Status) error {
	if status.Dirty {
		return fmt.Errorf("migration %04d is dirty; verify the actual schema and follow the migration recovery guide", status.Version)
	}
	if status.Version < 31 {
		return fmt.Errorf("agent runtime needs migration 0031 or later (database version %d); run go run ./cmd/migrate up", status.Version)
	}
	var guarded bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_trigger
		WHERE tgrelid = to_regclass('agent_approvals') AND tgname = 'agent_approvals_native_writes_only'
		AND tgenabled IN ('O', 'A'))`).Scan(&guarded); err != nil {
		return fmt.Errorf("query legacy approval write guard: %w", err)
	}
	if !guarded {
		return errors.New("legacy approval write guard is not enabled; inspect migration 0031 before starting")
	}
	return nil
}

func newEmbedder(ctx context.Context, cfg *config.Config, db *gorm.DB, log *zap.Logger) (*platform.Embedder, error) {
	// —— 向量模型 ——
	//
	// 两个独立判断：
	//   1. 列维度自检——无论配没配模型都要做。schema 与代码常量不一致时，
	//      每次写入都会失败，而且错误会被包成一句看不出原因的 process_failed。
	//   2. 建客户端——三件配置齐全才建；未配置是合法状态，
	//      导入照常、向量化跳过（状态 skipped），不影响现有功能。
	columnType, err := platform.VectorColumnType(ctx, db, "document_chunks", "embedding")
	if err != nil {
		return nil, err
	}
	wantType := fmt.Sprintf("vector(%d)", knowledge.EmbeddingDimensions)
	if columnType != wantType {
		return nil, fmt.Errorf(
			"vector column mismatch: document_chunks.embedding is %s, code expects %s; "+
				"run `go run ./cmd/migrate up`, or change knowledge.EmbeddingDimensions together with a migration",
			columnType, wantType)
	}

	if !cfg.IsEmbeddingConfigured() {
		log.Info("embedding model not configured, documents will be chunked without vectors")
		return nil, nil
	}
	embedder, err := platform.NewEmbedder(platform.EmbeddingOptions{
		APIBase:    cfg.Embedding.APIBase,
		APIKey:     cfg.Embedding.APIKey,
		Model:      cfg.Embedding.Model,
		Dimensions: knowledge.EmbeddingDimensions,
		Timeout:    cfg.Embedding.Timeout,
		BatchSize:  cfg.Embedding.BatchSize,
	})
	if err != nil {
		return nil, err
	}
	log.Info("embedding model ready",
		zap.String("model", cfg.Embedding.Model),
		zap.Int("dimensions", knowledge.EmbeddingDimensions),
		zap.Int("batch_size", cfg.Embedding.BatchSize),
		zap.Duration("timeout", cfg.Embedding.Timeout),
	)
	return embedder, nil
}
