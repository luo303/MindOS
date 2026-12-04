package knowledge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/luo303/mindos/backend/internal/platform"
)

// FileInput 是一次文件导入请求。
type FileInput struct {
	Filename   string
	Content    io.Reader
	Collection string
	Tags       []string
}

// NoteInput 是一次笔记导入请求。
type NoteInput struct {
	Title      string
	Content    string
	Collection string
	Tags       []string
}

// ImportResult 是异步受理时的文档快照。
type ImportResult struct {
	Document *Document
	// MessageID 是本次受理写入 outbox 的消息编号；Existed 为 true 时为空。
	//
	MessageID string
	// Existed 表示"同内容的文档已存在，本次没有写入任何新记录"。
	Existed bool
}

// StartFileImport 校验文件并保存原文，再受理后台切分任务。
func (s *Service) StartFileImport(ctx context.Context, ownerID int64, in FileInput) (*ImportResult, error) {
	mime, ok := MIMEByFilename(in.Filename)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedType, filepath.Ext(in.Filename))
	}

	data, err := readAllLimited(in.Content, s.maxUploadBytes)
	if err != nil {
		return nil, err
	}
	if _, data, err = normalizeText(data); err != nil {
		return nil, err
	}
	collection, tags, err := normalizeMetadata(in.Collection, in.Tags)
	if err != nil {
		return nil, err
	}

	// 先保存原文，避免提交后无法读取文件。
	saved, err := s.store.Save(ctx, data)
	if err != nil {
		return nil, fmt.Errorf("save document file: %w", err)
	}

	doc := &Document{
		OwnerID:     ownerID,
		Title:       titleFromFilename(in.Filename),
		MIME:        mime,
		SizeBytes:   int64(len(data)),
		ContentHash: saved.Hash,
		SourceType:  SourceFile,
		StoragePath: &saved.RelPath,
		Collection:  collection,
		Tags:        tags,
		Status:      StatusPending,
	}
	return s.startImport(ctx, ownerID, doc, &saved)
}

// StartNoteImport 保存 Markdown 笔记并受理后台切分任务。
func (s *Service) StartNoteImport(ctx context.Context, ownerID int64, in NoteInput) (*ImportResult, error) {
	if int64(len(in.Content)) > s.maxUploadBytes {
		return nil, ErrTooLarge
	}
	text, data, err := normalizeText([]byte(in.Content))
	if err != nil {
		return nil, err
	}
	collection, tags, err := normalizeMetadata(in.Collection, in.Tags)
	if err != nil {
		return nil, err
	}

	doc := &Document{
		OwnerID:     ownerID,
		Title:       titleForNote(in.Title, text),
		MIME:        MIMEMarkdown,
		SizeBytes:   int64(len(data)),
		ContentHash: platform.ContentHash(data),
		SourceType:  SourceNote,
		Content:     &text,
		Collection:  collection,
		Tags:        tags,
		Status:      StatusPending,
	}
	return s.startImport(ctx, ownerID, doc, nil)
}

// startImport 用内容哈希冲突识别重复导入。命中既有记录时必须保留共享原文。
func (s *Service) startImport(ctx context.Context, ownerID int64, doc *Document, saved *platform.SavedFile) (*ImportResult, error) {
	messageID, err := s.repo.CreateWithTask(ctx, doc, KindDocumentImport)
	if err == nil {
		return &ImportResult{Document: doc, MessageID: messageID}, nil
	}
	if errors.Is(err, ErrDuplicate) {
		existing, getErr := s.repo.GetByContentHash(ctx, ownerID, doc.ContentHash)
		if getErr == nil {
			return &ImportResult{Document: existing, Existed: true}, nil
		}
		// 读回失败时保留原来的冲突结果。
		return nil, err
	}
	if saved != nil && !saved.Reused {
		if rmErr := s.store.Remove(ctx, saved.RelPath); rmErr != nil {
			return nil, errors.Join(err, fmt.Errorf("cleanup stored file: %w", rmErr))
		}
	}
	return nil, err
}

// 多读一个字节以区分恰好达到上限与超限。
func readAllLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read document: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	return data, nil
}

func titleFromFilename(name string) string {
	base := filepath.Base(name)
	title := strings.TrimSpace(strings.TrimSuffix(base, filepath.Ext(base)))
	if title == "" {
		return "未命名文档"
	}
	return truncateRunes(title, 200)
}

func titleForNote(title, content string) string {
	if t := strings.TrimSpace(title); t != "" {
		return truncateRunes(t, 200)
	}
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "#"))
		if line != "" {
			return truncateRunes(line, 60)
		}
	}
	return "未命名笔记"
}
