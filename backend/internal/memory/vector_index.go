package memory

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"time"

	"github.com/pgvector/pgvector-go"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Embedder 是与知识库共用的向量服务能力，不复用知识或会话的索引。
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, int64, error)
}

// WithEmbeddings 在服务启动时启用独立的记忆向量读模型。
func (service *Service) WithEmbeddings(embedder Embedder, endpoint, model string) *Service {
	service.embedder = embedder
	service.modelKey = fmt.Sprintf("%x", sha256.Sum256([]byte(endpoint+"\x00"+model)))
	return service
}

func validMemoryVector(vector []float32) bool {
	if len(vector) != 1024 {
		return false
	}
	nonzero := false
	for _, value := range vector {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return false
		}
		nonzero = nonzero || value != 0
	}
	return nonzero
}

func (service *Service) indexMemoryVectors(ctx context.Context) error {
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	var rows []Memory
	err := service.repo.db.WithContext(readCtx).Raw(`WITH pending AS (
		SELECT m.id, m.owner_id, m.version, m.value, m.scope, m.category, m.updated_at FROM memories m
		LEFT JOIN memory_vectors v ON v.owner_id = m.owner_id AND v.memory_id = m.id
		LEFT JOIN memory_settings s ON s.owner_id = m.owner_id
		WHERE m.status = 'active' AND (m.expires_at IS NULL OR m.expires_at > now()) AND coalesce(s.mode, 'auto') <> 'off'
		AND (v.memory_id IS NULL OR v.version <> m.version OR v.model_key <> ? OR v.retry_at <= now()))
		SELECT id, owner_id, version, value, scope, category FROM pending
		WHERE owner_id = (SELECT owner_id FROM pending ORDER BY updated_at, id LIMIT 1)
		ORDER BY updated_at, id LIMIT 12`, service.modelKey).Scan(&rows).Error
	cancel()
	if err != nil || len(rows) == 0 {
		return err
	}
	texts := make([]string, 0, len(rows))
	for _, row := range rows {
		texts = append(texts, row.Category+" "+row.Scope+" "+row.Value)
	}
	vectorCtx, cancelVector := context.WithTimeout(ctx, 15*time.Second)
	vectors, _, vectorErr := service.embedder.Embed(vectorCtx, texts)
	cancelVector()
	writeCtx, cancelWrite := context.WithTimeout(ctx, 2*time.Second)
	defer cancelWrite()
	for index, row := range rows {
		var vector any
		var retryAt any
		if vectorErr == nil && len(vectors) == len(rows) && validMemoryVector(vectors[index]) {
			vector = pgvector.NewVector(vectors[index])
		} else {
			retryAt = time.Now().UTC().Add(10 * time.Minute)
		}
		write := func(tx *gorm.DB) error {
			result := tx.Exec(`INSERT INTO memory_vectors(owner_id, memory_id, version, model_key, embedding, retry_at)
			SELECT m.owner_id, m.id, m.version, ?, CAST(? AS vector), ? FROM memories m
			WHERE m.owner_id = ? AND m.id = ? AND m.version = ? AND m.status = 'active' AND (m.expires_at IS NULL OR m.expires_at > now())
			AND NOT EXISTS (SELECT 1 FROM memory_settings s WHERE s.owner_id = m.owner_id AND s.mode = 'off')
			ON CONFLICT(owner_id, memory_id) DO UPDATE SET version = excluded.version, model_key = excluded.model_key,
				embedding = excluded.embedding, retry_at = excluded.retry_at
			WHERE memory_vectors.version <= excluded.version
			AND (memory_vectors.version < excluded.version OR memory_vectors.model_key <> excluded.model_key OR memory_vectors.embedding IS NULL)`,
				service.modelKey, vector, retryAt, row.OwnerID, row.ID, row.Version)
			if result.Error != nil || result.RowsAffected == 0 || vector == nil {
				return result.Error
			}
			return service.repo.enqueueIndexSync(tx, row.OwnerID, row.ID, row.Version)
		}
		if err := service.repo.db.WithContext(writeCtx).Transaction(write); err != nil {
			return err
		}
	}
	if vectorErr != nil {
		return fmt.Errorf("memory embedding failed; retry scheduled")
	}
	return nil
}

// RunVectorIndexer 后台生成当前版本的记忆向量；未配置向量服务时直接退出。
func (service *Service) RunVectorIndexer(ctx context.Context, log *zap.Logger) {
	if service.embedder == nil {
		return
	}
	defer func() {
		if recover() != nil {
			log.Error("memory vector indexer panicked")
		}
	}()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := service.indexMemoryVectors(ctx); err != nil && ctx.Err() == nil {
				log.Warn("refresh memory vectors failed", zap.Error(err))
			}
		}
	}
}
