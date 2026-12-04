package knowledge

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/outbox"
)

// 检索投影事件只携带文档 ID，索引器从 PostgreSQL 读取最新内容。
const (
	SearchTopicDocumentUpsert = "search.document.upsert"
	SearchTopicDocumentDelete = "search.document.delete"
)

// appendSearchEventTx 在业务事务中按需推进投影版本，并写入检索事件。
func appendSearchEventTx(ctx context.Context, tx *gorm.DB, topic string, documentID int64) error {
	if topic == SearchTopicDocumentUpsert {
		if err := advanceDocumentProjection(tx, documentID); err != nil {
			return err
		}
	}
	msg := outbox.New(topic, strconv.FormatInt(documentID, 10), map[string]any{
		"document_id": documentID,
	})
	return outbox.AppendTx(ctx, tx, msg)
}

const projectionAdvance = ` ON CONFLICT (document_id) DO UPDATE SET
	desired_version = document_search_sync.desired_version + 1,
	slots = greatest(document_search_sync.slots, excluded.slots), status = 'pending', attempts = 0,
	available_at = now(), lease_token = NULL, last_error = NULL`

func advanceDocumentProjection(tx *gorm.DB, documentID int64) error {
	return tx.Exec(`INSERT INTO document_search_sync (document_id, owner_id, slots)
		SELECT d.id, d.owner_id, coalesce((SELECT max(c.seq) + 1 FROM document_chunks c WHERE c.document_id = d.id), 0)
		FROM documents d WHERE d.id = ?`+projectionAdvance, documentID).Error
}

func advanceDeletedProjection(tx *gorm.DB, ownerID, documentID int64) error {
	return tx.Exec(`INSERT INTO document_search_sync (document_id, owner_id) VALUES (?, ?)`+projectionAdvance, documentID, ownerID).Error
}

const (
	projectionLease       = 45 * time.Second
	projectionTimeout     = 25 * time.Second
	projectionMaxAttempts = 8
)

type projectionWork struct {
	DocumentID     int64
	OwnerID        int64
	DesiredVersion int64
	Slots          int
	FirstSlot      int `gorm:"-"`
	Attempts       int
	LeaseToken     string
}

func (indexer *SearchIndexer) claimProjection(ctx context.Context, documentID int64) (projectionWork, error) {
	var work projectionWork
	result := indexer.db.WithContext(ctx).Raw(`UPDATE document_search_sync SET status='running', lease_token=?,
		available_at=now() + make_interval(secs => ?)
		WHERE document_id=? AND status IN ('pending', 'running') AND available_at <= now()
		RETURNING document_id, owner_id, desired_version, slots, attempts, lease_token::text AS lease_token`,
		uuid.NewString(), int(projectionLease.Seconds()), documentID).Scan(&work)
	if result.Error != nil {
		return work, fmt.Errorf("claim document projection: %w", result.Error)
	}
	return work, nil
}

func (indexer *SearchIndexer) snapshotProjection(ctx context.Context, work projectionWork) (Document, []indexChunk, bool, error) {
	var doc Document
	var chunks []indexChunk
	var claimed int64
	err := indexer.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(`SELECT count(*) FROM document_search_sync
			WHERE document_id=? AND desired_version=? AND lease_token=?`, work.DocumentID, work.DesiredVersion, work.LeaseToken).Scan(&claimed).Error; err != nil || claimed == 0 {
			return err
		}
		err := tx.Select("id", "title", "collection", "tags").Where("id = ? AND owner_id = ?", work.DocumentID, work.OwnerID).Take(&doc).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return tx.Raw(`SELECT id, seq, content, heading, start_offset, end_offset, embed_model, embedding::text AS embedding_text
			FROM document_chunks WHERE document_id=? ORDER BY seq`, work.DocumentID).Scan(&chunks).Error
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return doc, chunks, claimed == 1, err
}

func (indexer *SearchIndexer) finishProjection(ctx context.Context, work projectionWork, syncErr error) error {
	writeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	query := indexer.db.WithContext(writeCtx).Table("document_search_sync").Where(
		"document_id = ? AND desired_version = ? AND lease_token = ?", work.DocumentID, work.DesiredVersion, work.LeaseToken)
	if syncErr == nil {
		return query.Updates(map[string]any{
			"status": "synced", "applied_version": work.DesiredVersion, "lease_token": nil,
			"last_error": nil, "synced_at": gorm.Expr("now()"),
		}).Error
	}
	attempts := work.Attempts + 1
	status := "pending"
	if attempts >= projectionMaxAttempts {
		status = "failed"
	}
	delay := min(3*time.Second<<min(work.Attempts, 7), 5*time.Minute)
	result := query.Updates(map[string]any{
		"status": status, "attempts": attempts, "lease_token": nil, "last_error": syncErr.Error(),
		"available_at": gorm.Expr("now() + make_interval(secs => ?)", int(delay.Seconds())),
	})
	if result.Error == nil && result.RowsAffected > 0 {
		indexer.log.Warn("knowledge projection attempt failed", zap.Int64("document_id", work.DocumentID),
			zap.Int64("version", work.DesiredVersion), zap.Int("attempt", attempts), zap.String("status", status), zap.Error(syncErr))
	}
	return result.Error
}

// RunReconciliation 补扫缺少队列唤醒或租约已过期的投影任务。
func (indexer *SearchIndexer) RunReconciliation(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if _, err := indexer.ReconcileDue(ctx, 20); err != nil && ctx.Err() == nil {
			indexer.log.Warn("reconcile knowledge projections", zap.Error(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// ReconcileDue 处理至多 limit 条到期任务，返回开始处理的批次大小。
func (indexer *SearchIndexer) ReconcileDue(ctx context.Context, limit int) (int, error) {
	var ids []int64
	readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	err := indexer.db.WithContext(readCtx).Table("document_search_sync").
		Where("status IN ('pending', 'running') AND available_at <= now()").
		Order("available_at, document_id").Limit(limit).Pluck("document_id", &ids).Error
	cancel()
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := indexer.UpsertDocument(ctx, id); err != nil {
			return len(ids), err
		}
	}
	return len(ids), nil
}

// ProjectionStatus 是运维读取的状态汇总，不返回正文。
type ProjectionStatus struct {
	Status string
	Total  int64
}

// ReadProjectionStatus 只供受信的运维命令读取，documentID 为零表示全部文档。
func (r *Repository) ReadProjectionStatus(ctx context.Context, documentID int64) ([]ProjectionStatus, error) {
	var status []ProjectionStatus
	err := projectionScope(r.db.WithContext(ctx), documentID).Select("status, count(*) AS total").Group("status").Order("status").Scan(&status).Error
	return status, err
}

// RequeueProjections 只供受信的运维命令使用；重建时会重新投影同步过的版本与墓碑。
func (r *Repository) RequeueProjections(ctx context.Context, documentID int64, rebuild bool) (int64, error) {
	query := projectionScope(r.db.WithContext(ctx), documentID)
	if !rebuild {
		query = query.Where("status = 'failed'")
	} else {
		query = query.Where("document_id > 0")
	}
	result := query.Updates(map[string]any{
		"desired_version": gorm.Expr("desired_version + 1"), "status": "pending",
		"attempts": 0, "available_at": gorm.Expr("now()"), "lease_token": nil, "last_error": nil,
	})
	return result.RowsAffected, result.Error
}

func projectionScope(db *gorm.DB, documentID int64) *gorm.DB {
	query := db.Table("document_search_sync")
	if documentID > 0 {
		query = query.Where("document_id = ?", documentID)
	}
	return query
}
