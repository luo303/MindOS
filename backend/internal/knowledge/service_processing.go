package knowledge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"unicode/utf8"

	"github.com/luo303/mindos/backend/internal/task"
)

// 任务类型与 outbox topic 对应。
const (
	KindDocumentImport  = "document.import"
	KindDocumentReindex = "document.reindex"
	// KindDocumentEmbed 只重算向量，保留分块 ID。
	KindDocumentEmbed = "document.embed"
)

// GetInternal 供消费端使用，id 必须来自可信的内部消息。
func (s *Service) GetInternal(ctx context.Context, id int64) (*Document, error) {
	return s.repo.GetInternal(ctx, id)
}

// StartReindex 排入重索引任务。原文可用性由 worker 检查。
func (s *Service) StartReindex(ctx context.Context, ownerID, id int64) (*ImportResult, error) {
	doc, err := s.repo.Get(ctx, ownerID, id)
	if err != nil {
		return nil, err
	}
	messageID, err := s.repo.MarkIndexingWithTask(ctx, ownerID, id, KindDocumentReindex)
	if err != nil {
		if errors.Is(err, ErrDuplicate) {
			return nil, ErrReindexRunning
		}
		return nil, err
	}
	doc.Status = StatusIndexing
	return &ImportResult{Document: doc, MessageID: messageID}, nil
}

// ProcessImport 切分新导入的文档，任务状态由 worker 写回。
func (s *Service) ProcessImport(ctx context.Context, documentID int64) error {
	return s.processDocument(ctx, documentID)
}

// ProcessReindex 重新切分已有文档。新分块就绪后才会替换旧分块。
func (s *Service) ProcessReindex(ctx context.Context, documentID int64) error {
	return s.processDocument(ctx, documentID)
}

func (s *Service) processDocument(ctx context.Context, documentID int64) error {
	doc, err := s.repo.GetInternal(ctx, documentID)
	if err != nil {
		return err
	}
	text, err := s.sourceText(ctx, doc)
	if err != nil {
		return err
	}
	blocks, err := Parse(doc.MIME, text)
	if err != nil {
		return err
	}
	chunks := Split(text, blocks, DefaultChunkOptions)
	if len(chunks) == 0 {
		return ErrEmptyDocument
	}
	return s.repo.FinishImport(ctx, documentID, chunks, s.embedder != nil)
}

// MarkProcessingFailed 记录导入或重索引的最终失败，由 worker 在停止重试时调用。
func (s *Service) MarkProcessingFailed(ctx context.Context, documentID int64, cause error) error {
	return s.repo.MarkFailed(ctx, documentID, ErrorCode(cause), cause.Error())
}

// CancelProcessing 取消排队中的导入和重索引，运行中的任务交给 worker 收尾。
func (s *Service) CancelProcessing(ctx context.Context, ownerID, id int64) (*Document, error) {
	if _, err := s.repo.Get(ctx, ownerID, id); err != nil {
		return nil, err
	}
	if s.tasks == nil {
		return nil, ErrNoProcessing
	}
	active, err := s.tasks.ListActive(ctx, task.TargetDocument, id)
	if err != nil {
		return nil, err
	}
	cancellable, running := false, false
	for _, t := range active {
		if t.Type == KindDocumentEmbed {
			continue
		}
		cancellable = true
		// 只有 pending 可以直接取消。
		cancelled, err := s.tasks.CancelPending(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		if !cancelled {
			running = true
			continue
		}
		if err := s.SettleCancelled(ctx, id, t.Type); err != nil {
			return nil, err
		}
	}
	if !cancellable {
		return nil, ErrNoProcessing
	}

	if running {
		if err := s.repo.MarkCancelling(ctx, id); err != nil {
			return nil, err
		}
	}
	return s.repo.Get(ctx, ownerID, id)
}

// SettleCancelled 在排队任务取消或 worker 停止后写入业务终态。
func (s *Service) SettleCancelled(ctx context.Context, documentID int64, kind string) error {
	switch kind {
	case KindDocumentEmbed:
		return s.repo.MarkEmbedFailed(ctx, documentID, "cancelled", "向量化已取消")
	case KindDocumentReindex:
		return s.repo.MarkReady(ctx, documentID)
	}
	doc, err := s.repo.GetInternal(ctx, documentID)
	if err != nil {
		return err
	}
	if doc.ChunkCount > 0 {
		// 取消请求与处理完成并发时保留已写入的分块。
		return s.repo.MarkReady(ctx, documentID)
	}
	return s.repo.MarkFailed(ctx, documentID, "cancelled", "处理已取消")
}

func (s *Service) sourceText(ctx context.Context, doc *Document) (string, error) {
	if doc.StoragePath != nil {
		data, err := s.store.Read(ctx, *doc.StoragePath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return "", fmt.Errorf("%w: file %s is gone", ErrSourceMissing, *doc.StoragePath)
			}
			// 临时存储故障可重试。
			return "", fmt.Errorf("%w: %w", ErrStorageUnavailable, err)
		}
		// 偏移以去掉 BOM 的原文为准。
		text, _, err := normalizeText(data)
		return text, err
	}
	if doc.Content != nil {
		text, _, err := normalizeText([]byte(*doc.Content))
		return text, err
	}
	return "", ErrSourceMissing
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// normalizeText 让内容哈希和分块偏移都以去掉 BOM 的原文为准。
func normalizeText(data []byte) (text string, cleaned []byte, err error) {
	data = bytes.TrimPrefix(data, utf8BOM)
	if !utf8.Valid(data) {
		return "", nil, ErrNotUTF8
	}
	text = string(data)
	if strings.TrimSpace(text) == "" {
		return "", nil, ErrEmptyDocument
	}
	return text, data, nil
}
