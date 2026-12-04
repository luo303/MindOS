package knowledge

import (
	"context"
	"fmt"
	"time"

	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"
)

// ChunkSource 包含生成向量所需的分块字段。
type ChunkSource struct {
	ID      int64  `gorm:"column:id"`
	Seq     int    `gorm:"column:seq"`
	Content string `gorm:"column:content"`
}

// ListChunkSources 按 seq 升序返回分块的 id 与正文，不读 embedding 与 tsv。
func (r *Repository) ListChunkSources(ctx context.Context, documentID int64) ([]ChunkSource, error) {
	rows := make([]ChunkSource, 0, 32)
	err := r.db.WithContext(ctx).Model(&Chunk{}).
		Select("id", "seq", "content").
		Where("document_id = ?", documentID).
		Order("seq ASC").
		Find(&rows).Error
	if err != nil {
		return nil, translateError("list chunk sources", err)
	}
	return rows, nil
}

// ChunkVector 是一条待写回的分块向量。
type ChunkVector struct {
	ID     int64
	Vector []float32
}

// SaveEmbeddings 在同一事务中写入向量与文档状态。
// 分块 ID 因重索引失效时，整批回滚并返回 ErrStaleChunks。
func (r *Repository) SaveEmbeddings(ctx context.Context, documentID int64, model string, dimensions int, vectors []ChunkVector) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		for _, v := range vectors {
			if len(v.Vector) != EmbeddingDimensions {
				return fmt.Errorf("knowledge: chunk %d has %d dimensions, expected %d",
					v.ID, len(v.Vector), EmbeddingDimensions)
			}
			res := tx.Exec(
				`UPDATE document_chunks
				    SET embedding = CAST(? AS vector), embed_model = ?, embedded_at = ?
				  WHERE id = ? AND document_id = ?`,
				pgvector.NewVector(v.Vector).String(), model, now, v.ID, documentID)
			if res.Error != nil {
				return fmt.Errorf("update vector for chunk %d: %w", v.ID, res.Error)
			}
			if res.RowsAffected == 0 {
				return ErrStaleChunks
			}
		}
		if err := tx.Model(&Document{}).Where("id = ?", documentID).
			Updates(map[string]any{
				"embed_status":        EmbedStatusDone,
				"embed_model":         model,
				"embed_dimensions":    dimensions,
				"embedded_chunks":     len(vectors),
				"embedded_at":         now,
				"embed_error_code":    nil,
				"embed_error_message": nil,
				"updated_at":          now,
			}).Error; err != nil {
			return err
		}
		return appendSearchEventTx(ctx, tx, SearchTopicDocumentUpsert, documentID)
	})
	return translateError("save embeddings", err)
}

// MarkEmbedRunning 把文档的向量化状态置为进行中，并清掉上一次的错误。
func (r *Repository) MarkEmbedRunning(ctx context.Context, documentID int64) error {
	err := r.db.WithContext(ctx).Model(&Document{}).Where("id = ?", documentID).
		Updates(map[string]any{
			"embed_status":        EmbedStatusRunning,
			"embed_error_code":    nil,
			"embed_error_message": nil,
			"updated_at":          time.Now().UTC(),
		}).Error
	return translateError("mark embed running", err)
}

// MarkEmbedFailed 只更新向量化状态和错误。
func (r *Repository) MarkEmbedFailed(ctx context.Context, documentID int64, code, message string) error {
	err := r.db.WithContext(ctx).Model(&Document{}).Where("id = ?", documentID).
		Updates(map[string]any{
			"embed_status":        EmbedStatusFailed,
			"embed_error_code":    code,
			"embed_error_message": message,
			"updated_at":          time.Now().UTC(),
		}).Error
	return translateError("mark embed failed", err)
}

// MarkEmbedPendingWithTask 原子更新向量化状态并创建任务。
func (r *Repository) MarkEmbedPendingWithTask(ctx context.Context, ownerID, documentID int64, kind string) (string, error) {
	var messageID string
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&Document{}).Where("owner_id = ? AND id = ?", ownerID, documentID).
			Updates(map[string]any{
				"embed_status": EmbedStatusPending,
				"updated_at":   time.Now().UTC(),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		var err error
		messageID, err = appendTaskAndOutbox(ctx, tx, documentID, kind)
		return err
	})
	return messageID, translateError("mark embed pending with task", err)
}

// embedCandidate 让向量回填和剩余数量共用筛选条件，包括模型已过时的文档。
func embedCandidate(db *gorm.DB, ownerID int64, model string) *gorm.DB {
	return db.Where("owner_id = ?", ownerID).
		Where("status = ?", StatusReady).
		Where("chunk_count > 0").
		Where("(embed_status <> ? OR embed_model IS DISTINCT FROM ?)", EmbedStatusDone, model)
}

// ListEmbedCandidates 返回最多 limit 个待向量化的文档 id，按 id 升序（先来先排）。
func (r *Repository) ListEmbedCandidates(ctx context.Context, ownerID int64, model string, limit int) ([]int64, error) {
	ids := make([]int64, 0, limit)
	err := embedCandidate(r.db.WithContext(ctx).Model(&Document{}), ownerID, model).
		Order("id ASC").
		Limit(limit).
		Pluck("id", &ids).Error
	if err != nil {
		return nil, translateError("list embed candidates", err)
	}
	return ids, nil
}

// CountEmbedCandidates 返回剩余候选数，供回填报告 remaining。
func (r *Repository) CountEmbedCandidates(ctx context.Context, ownerID int64, model string) (int64, error) {
	var total int64
	err := embedCandidate(r.db.WithContext(ctx).Model(&Document{}), ownerID, model).Count(&total).Error
	if err != nil {
		return 0, translateError("count embed candidates", err)
	}
	return total, nil
}
