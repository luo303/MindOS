package knowledge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Repository 是 documents / document_chunks 的数据访问。
type Repository struct {
	db *gorm.DB
}

// NewRepository 使用注入的数据库连接。
func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

var documentColumns = []string{
	"id", "owner_id", "title", "source_type", "mime", "size_bytes", "content_hash",
	"storage_path", "content", "collection", "tags", "status", "chunk_count",
	"error_code", "error_message",
	"embed_status", "embed_model", "embed_dimensions", "embedded_chunks",
	"embed_error_code", "embed_error_message", "embedded_at",
	"created_at", "updated_at",
}

// Get 按拥有者与主键读取文档，ownerID 为零时仍应用归属条件。
func (r *Repository) Get(ctx context.Context, ownerID, id int64) (*Document, error) {
	var doc Document
	err := r.db.WithContext(ctx).
		Select(documentColumns).
		Where("owner_id = ? AND id = ?", ownerID, id).
		Take(&doc).Error
	if err != nil {
		return nil, translateError("get document", err)
	}
	return &doc, nil
}

// GetInternal 按主键读取文档，id 必须来自可信的内部任务。
func (r *Repository) GetInternal(ctx context.Context, id int64) (*Document, error) {
	var doc Document
	err := r.db.WithContext(ctx).
		Select(documentColumns).
		Where("id = ?", id).
		Take(&doc).Error
	if err != nil {
		return nil, translateError("get document internal", err)
	}
	return &doc, nil
}

// GetByContentHash 供幂等导入在唯一索引冲突后读取既有记录。
func (r *Repository) GetByContentHash(ctx context.Context, ownerID int64, hash string) (*Document, error) {
	var doc Document
	err := r.db.WithContext(ctx).
		Select(documentColumns).
		Where("owner_id = ? AND content_hash = ?", ownerID, hash).
		Take(&doc).Error
	if err != nil {
		return nil, translateError("get document by content hash", err)
	}
	return &doc, nil
}

// DocumentFilter 的零值只应用拥有者过滤。
type DocumentFilter struct {
	Collection *string
	Tag        *string
	Status     *string
}

// apply 让文档列表与计数共用归属和筛选条件。
func (f DocumentFilter) apply(ownerID int64, db *gorm.DB) *gorm.DB {
	db = db.Where("owner_id = ?", ownerID)
	if f.Collection != nil {
		db = db.Where("collection = ?", *f.Collection)
	}
	if f.Tag != nil {
		db = db.Where("? = ANY(tags)", *f.Tag)
	}
	if f.Status != nil {
		db = db.Where("status = ?", *f.Status)
	}
	return db
}

// List 按创建时间倒序分页，只返回该拥有者的文档。
func (r *Repository) List(ctx context.Context, ownerID int64, filter DocumentFilter, limit, offset int) ([]Document, error) {
	docs := make([]Document, 0, limit)
	err := filter.apply(ownerID, r.db.WithContext(ctx)).
		Select(documentColumns).
		Order("created_at DESC, id DESC").
		Limit(limit).
		Offset(offset).
		Find(&docs).Error
	if err != nil {
		return nil, translateError("list documents", err)
	}
	return docs, nil
}

// Count 返回满足条件的文档总数，供分页使用。
func (r *Repository) Count(ctx context.Context, ownerID int64, filter DocumentFilter) (int64, error) {
	var total int64
	if err := filter.apply(ownerID, r.db.WithContext(ctx).Model(&Document{})).Count(&total).Error; err != nil {
		return 0, translateError("count documents", err)
	}
	return total, nil
}

// DocumentPatch 的 nil 字段保持原值。
type DocumentPatch struct {
	Title      *string
	Collection *string
	Tags       *StringArray
}

// Update 修改文档元信息并安排检索投影更新。
func (r *Repository) Update(ctx context.Context, ownerID, id int64, patch DocumentPatch) error {
	updates := map[string]any{"updated_at": time.Now().UTC()}
	if patch.Title != nil {
		updates["title"] = *patch.Title
	}
	if patch.Collection != nil {
		// 未分类统一存为 NULL。
		if strings.TrimSpace(*patch.Collection) == "" {
			updates["collection"] = nil
		} else {
			updates["collection"] = strings.TrimSpace(*patch.Collection)
		}
	}
	if patch.Tags != nil {
		updates["tags"] = *patch.Tags
	}

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&Document{}).Where("owner_id = ? AND id = ?", ownerID, id).Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		return appendSearchEventTx(ctx, tx, SearchTopicDocumentUpsert, id)
	})
	return translateError("update document", err)
}

// chunkColumns 省略向量和数据库生成的 tsv。
var chunkColumns = []string{
	"id", "document_id", "seq", "content", "heading",
	"start_offset", "end_offset", "token_count", "created_at",
}

// ListChunks 按 seq 升序返回某个文档的分块。
func (r *Repository) ListChunks(ctx context.Context, ownerID, documentID int64, limit, offset int) ([]Chunk, error) {
	chunks := make([]Chunk, 0, limit)
	err := r.db.WithContext(ctx).
		Select(chunkColumns).
		Where("document_id = ?", documentID).
		Where("EXISTS (SELECT 1 FROM documents d WHERE d.id = document_chunks.document_id AND d.owner_id = ?)", ownerID).
		Order("seq ASC").
		Limit(limit).
		Offset(offset).
		Find(&chunks).Error
	if err != nil {
		return nil, translateError("list chunks", err)
	}
	return chunks, nil
}

// VisibleChunkIDs 在事实库确认可检索的片段，避免重用 ES 尚未下架的证据。
func (r *Repository) VisibleChunkIDs(ctx context.Context, ownerID int64, ids []int64) ([]int64, error) {
	var visible []int64
	err := r.db.WithContext(ctx).Table("document_chunks AS c").
		Joins("JOIN documents AS d ON d.id = c.document_id").
		Where("d.owner_id = ? AND d.status = ? AND c.id IN ?", ownerID, StatusReady, ids).
		Pluck("c.id", &visible).Error
	return visible, err
}

// CountChunks 返回某个文档的分块数。
func (r *Repository) CountChunks(ctx context.Context, ownerID, documentID int64) (int64, error) {
	var total int64
	err := r.db.WithContext(ctx).Model(&Chunk{}).
		Where("document_id = ?", documentID).
		Where("EXISTS (SELECT 1 FROM documents d WHERE d.id = document_chunks.document_id AND d.owner_id = ?)", ownerID).
		Count(&total).Error
	if err != nil {
		return 0, translateError("count chunks", err)
	}
	return total, nil
}

// Delete 删除文档，分块由外键级联删除，检索投影记录删除版本。
func (r *Repository) Delete(ctx context.Context, ownerID, id int64) error {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Delete(&Document{}, "owner_id = ? AND id = ?", ownerID, id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		if err := advanceDeletedProjection(tx, ownerID, id); err != nil {
			return err
		}
		return appendSearchEventTx(ctx, tx, SearchTopicDocumentDelete, id)
	})
	return translateError("delete document", err)
}

// StoragePathRefs 统计全库对共享原文的引用数，须在删除事务提交后调用。
func (r *Repository) StoragePathRefs(ctx context.Context, storagePath string) (int64, error) {
	var total int64
	err := r.db.WithContext(ctx).Model(&Document{}).
		Where("storage_path = ?", storagePath).
		Count(&total).Error
	if err != nil {
		return 0, translateError("count storage refs", err)
	}
	return total, nil
}

// translateError 依赖 platform.NewPostgres 启用 GORM 错误转换。
func translateError(op string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return ErrNotFound
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return ErrDuplicate
	default:
		return fmt.Errorf("knowledge: %s: %w", op, err)
	}
}
