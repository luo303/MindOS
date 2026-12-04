package knowledge

import (
	"context"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/outbox"
	"github.com/luo303/mindos/backend/internal/task"
)

// CreateWithChunks 在同一事务中写入文档与全部分块。
func (r *Repository) CreateWithChunks(ctx context.Context, doc *Document, chunks []Chunk) error {
	doc.ChunkCount = len(chunks)

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(doc).Error; err != nil {
			return err
		}
		if len(chunks) == 0 {
			return nil
		}
		for i := range chunks {
			chunks[i].DocumentID = doc.ID
		}
		if err := tx.CreateInBatches(chunks, 200).Error; err != nil {
			return err
		}
		return appendSearchEventTx(ctx, tx, SearchTopicDocumentUpsert, doc.ID)
	})
	return translateError("create document", err)
}

// CreateWithTask 原子写入待处理文档、任务与 outbox 消息，返回消息编号。
func (r *Repository) CreateWithTask(ctx context.Context, doc *Document, kind string) (string, error) {
	doc.ChunkCount = 0
	var messageID string
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(doc).Error; err != nil {
			return err
		}
		var err error
		messageID, err = appendTaskAndOutbox(ctx, tx, doc.ID, kind)
		return err
	})
	return messageID, translateError("create document with task", err)
}

// MarkIndexingWithTask 原子更新文档状态并创建重索引任务。任务冲突会回滚状态变更。
func (r *Repository) MarkIndexingWithTask(ctx context.Context, ownerID, documentID int64, kind string) (string, error) {
	var messageID string
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&Document{}).Where("owner_id = ? AND id = ?", ownerID, documentID).
			Updates(map[string]any{
				"status":     StatusIndexing,
				"updated_at": time.Now().UTC(),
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
	return messageID, translateError("mark indexing with task", err)
}

// MarkFailed 记录切分最终失败。向量化失败由 MarkEmbedFailed 单独记录。
func (r *Repository) MarkFailed(ctx context.Context, documentID int64, code, message string) error {
	err := r.db.WithContext(ctx).Model(&Document{}).Where("id = ?", documentID).
		Updates(map[string]any{
			"status":        StatusFailed,
			"error_code":    code,
			"error_message": message,
			"updated_at":    time.Now().UTC(),
		}).Error
	return translateError("mark document failed", err)
}

// MarkCancelling 记录取消请求，worker 停止后再写终态。
func (r *Repository) MarkCancelling(ctx context.Context, documentID int64) error {
	err := r.db.WithContext(ctx).Model(&Document{}).Where("id = ?", documentID).
		Updates(map[string]any{
			"status":     StatusCancelling,
			"updated_at": time.Now().UTC(),
		}).Error
	return translateError("mark document cancelling", err)
}

// MarkReady 把文档置为 ready（用于重索引被取消：旧分块完好，文档本身没问题）。
func (r *Repository) MarkReady(ctx context.Context, documentID int64) error {
	err := r.db.WithContext(ctx).Model(&Document{}).Where("id = ?", documentID).
		Updates(map[string]any{
			"status":        StatusReady,
			"error_code":    nil,
			"error_message": nil,
			"updated_at":    time.Now().UTC(),
		}).Error
	return translateError("mark document ready", err)
}

// ReplaceChunks 在同一事务中替换全部分块并更新计数和检索投影。
func (r *Repository) ReplaceChunks(ctx context.Context, documentID int64, chunks []Chunk) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := replaceChunks(tx, documentID, chunks); err != nil {
			return err
		}
		return appendSearchEventTx(ctx, tx, SearchTopicDocumentUpsert, documentID)
	})
	return translateError("replace chunks", err)
}

// FinishImport 原子替换分块、更新文档状态，并按需排向量化任务。
func (r *Repository) FinishImport(ctx context.Context, documentID int64, chunks []Chunk, enqueueEmbed bool) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := replaceChunks(tx, documentID, chunks); err != nil {
			return err
		}
		now := time.Now().UTC()
		updates := map[string]any{
			"status":           StatusReady,
			"error_code":       nil,
			"error_message":    nil,
			"updated_at":       now,
			"embed_model":      nil,
			"embed_dimensions": nil,
			"embedded_chunks":  0,
			"embedded_at":      nil,
		}
		if enqueueEmbed {
			// 先使旧任务失效，避免新任务触发 tasks_active_uniq。
			if err := cancelEmbedTasks(tx, documentID); err != nil {
				return err
			}
			updates["embed_status"] = EmbedStatusPending
			updates["embed_error_code"] = nil
			updates["embed_error_message"] = nil
			if _, err := appendTaskAndOutbox(ctx, tx, documentID, KindDocumentEmbed); err != nil {
				return err
			}
		} else {
			updates["embed_status"] = EmbedStatusSkipped
			updates["embed_error_code"] = EmbedNotConfiguredCode
			updates["embed_error_message"] = "未配置向量模型，本次只做切分"
		}
		if err := tx.Model(&Document{}).Where("id = ?", documentID).Updates(updates).Error; err != nil {
			return err
		}
		return appendSearchEventTx(ctx, tx, SearchTopicDocumentUpsert, documentID)
	})
	return translateError("finish import", err)
}

// replaceChunks 在调用方的事务中替换分块并更新计数。
func replaceChunks(tx *gorm.DB, documentID int64, chunks []Chunk) error {
	// 空结果仍需要区分文档不存在。
	var exists int64
	if err := tx.Model(&Document{}).Where("id = ?", documentID).Count(&exists).Error; err != nil {
		return err
	}
	if exists == 0 {
		return gorm.ErrRecordNotFound
	}
	if err := tx.Where("document_id = ?", documentID).Delete(&Chunk{}).Error; err != nil {
		return err
	}
	for i := range chunks {
		chunks[i].DocumentID = documentID
	}
	if len(chunks) > 0 {
		if err := tx.CreateInBatches(chunks, 200).Error; err != nil {
			return err
		}
	}
	// 空分块结果也要把计数写为零。
	return tx.Model(&Document{}).Where("id = ?", documentID).
		Updates(map[string]any{
			"chunk_count": len(chunks),
			"updated_at":  time.Now().UTC(),
		}).Error
}

// appendTaskAndOutbox 把刚创建的任务 ID 写入同一事务的消息。
func appendTaskAndOutbox(ctx context.Context, tx *gorm.DB, documentID int64, kind string) (string, error) {
	t := task.New(kind, documentID)
	if err := task.AppendTx(ctx, tx, t); err != nil {
		return "", err
	}
	msg := outbox.New(kind, strconv.FormatInt(documentID, 10), map[string]any{
		"document_id": documentID,
		"task_id":     t.ID,
	})
	if err := outbox.AppendTx(ctx, tx, msg); err != nil {
		return "", err
	}
	return msg.MessageID, nil
}

// cancelEmbedTasks 用 superseded 标记因分块变化而过时的向量化任务。
func cancelEmbedTasks(tx *gorm.DB, documentID int64) error {
	now := time.Now().UTC()
	return tx.Exec(
		`UPDATE tasks
		    SET status = 'cancelled', error_code = 'superseded',
		        error_message = '分块已更新，重新向量化',
		        updated_at = ?, finished_at = ?
		  WHERE type = ? AND target_type = ? AND target_id = ?
		    AND status IN ('pending', 'running')`,
		now, now, KindDocumentEmbed, "document", documentID).Error
}
