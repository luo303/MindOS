package knowledge

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/luo303/mindos/backend/internal/task"
)

// 重索引从原文重新切分：不是"再切一份追加"，而是整体替换。
func TestReindexRecomputesChunksFromStoredFile(t *testing.T) {
	svc, repo, store := newTestService(1 << 20)
	doc, _, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "a.md",
		Content:  strings.NewReader("# 旧标题\n\n旧正文。\n"),
	})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	oldChunkCount := len(repo.chunks[doc.ID])

	newText := "# 新标题\n\n新正文第一段。\n\n## 新小节\n\n新正文第二段。\n"
	store.files[*doc.StoragePath] = []byte(newText)

	updated, err := reindexNow(context.Background(), t, svc, testOwner, doc.ID)
	if err != nil {
		t.Fatalf("reindex: %v", err)
	}
	if updated.ChunkCount != len(repo.chunks[doc.ID]) {
		t.Errorf("chunk_count = %d, stored = %d", updated.ChunkCount, len(repo.chunks[doc.ID]))
	}
	if len(repo.chunks[doc.ID]) == oldChunkCount && oldChunkCount == 1 {
		// 新内容有两个章节，切出来的块数理应变化；固定成 1 说明没重算。
		t.Error("chunks were not recomputed from the new source")
	}
	// 偏移必须仍然能切回新原文（这是"重索引后引用还能定位"的前提）。
	runes := []rune(newText)
	for i, c := range repo.chunks[doc.ID] {
		if c.Seq != i {
			t.Errorf("chunk %d seq = %d", i, c.Seq)
		}
		if got := string(runes[c.StartOffset:c.EndOffset]); got != c.Content {
			t.Errorf("chunk %d offsets do not map back to the source", i)
		}
	}
	last := repo.chunks[doc.ID][len(repo.chunks[doc.ID])-1]
	if last.Heading == nil || *last.Heading != "新小节" {
		t.Errorf("last chunk heading = %v, want 新小节", last.Heading)
	}
}

// 替换失败时旧分块必须原封不动，否则用户重试前会看到一条空文档。
func TestReindexKeepsOldChunksWhenReplaceFails(t *testing.T) {
	svc, repo, _ := newTestService(1 << 20)
	doc, _, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "a.md",
		Content:  strings.NewReader("# 标题\n\n正文。\n"),
	})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	before := repo.chunks[doc.ID]

	repo.replaceErr = errors.New("database is down")
	if _, err := reindexNow(context.Background(), t, svc, testOwner, doc.ID); err == nil {
		t.Fatal("expected reindex to fail")
	}
	if len(repo.chunks[doc.ID]) != len(before) {
		t.Fatalf("old chunks changed: %d -> %d", len(before), len(repo.chunks[doc.ID]))
	}
}

func TestReindexMissingSource(t *testing.T) {
	svc, _, store := newTestService(1 << 20)
	doc, _, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "a.md",
		Content:  strings.NewReader("# 标题\n\n正文。\n"),
	})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	delete(store.files, *doc.StoragePath) // 原文被手工删掉

	if _, err := reindexNow(context.Background(), t, svc, testOwner, doc.ID); !errors.Is(err, ErrSourceMissing) {
		t.Fatalf("err = %v, want ErrSourceMissing", err)
	}
}

func TestReindexMissingDocument(t *testing.T) {
	svc, _, _ := newTestService(1 << 20)
	if _, err := reindexNow(context.Background(), t, svc, testOwner, 42); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// 笔记没有文件，重索引读的是 documents.content。
func TestReindexNoteUsesStoredContent(t *testing.T) {
	svc, repo, _ := newTestService(1 << 20)
	doc, _, err := importNote(context.Background(), t, svc, testOwner, NoteInput{
		Content: "# 标题\n\n正文。\n",
	})
	if err != nil {
		t.Fatalf("import note: %v", err)
	}
	updated, err := reindexNow(context.Background(), t, svc, testOwner, doc.ID)
	if err != nil {
		t.Fatalf("reindex: %v", err)
	}
	if len(repo.chunks[doc.ID]) == 0 || updated.ChunkCount == 0 {
		t.Error("note reindex must produce chunks")
	}
}

func reindexNow(ctx context.Context, t *testing.T, svc *Service, ownerID, id int64) (*Document, error) {
	t.Helper()
	if _, err := svc.StartReindex(ctx, ownerID, id); err != nil {
		return nil, err
	}
	if err := svc.ProcessReindex(ctx, id); err != nil {
		return nil, err
	}
	return svc.Get(ctx, ownerID, id)
}

// 取消导入：文档没成，标 failed 并写明原因；再取消一次返回"没有可取消的处理"。
func TestCancelProcessingImport(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newTestService(1 << 20)

	res, err := svc.StartNoteImport(ctx, testOwner, NoteInput{Content: "# 待取消\n\n正文。\n"})
	if err != nil {
		t.Fatalf("start note import: %v", err)
	}

	doc, err := svc.CancelProcessing(ctx, testOwner, res.Document.ID)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if doc.Status != StatusFailed {
		t.Errorf("status = %s, want failed", doc.Status)
	}
	if doc.ErrorCode == nil || *doc.ErrorCode != "cancelled" {
		t.Errorf("error_code = %v, want cancelled", doc.ErrorCode)
	}

	if _, err := svc.CancelProcessing(ctx, testOwner, res.Document.ID); !errors.Is(err, ErrNoProcessing) {
		t.Fatalf("second cancel error = %v, want ErrNoProcessing", err)
	}
}

// 取消重索引：旧分块完好，文档应退回 ready，而不是被标成失败。
func TestCancelProcessingReindexKeepsReady(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newTestService(1 << 20)

	res, err := svc.StartNoteImport(ctx, testOwner, NoteInput{Content: "# 标题\n\n正文。\n"})
	if err != nil {
		t.Fatalf("start note import: %v", err)
	}
	if _, _, err := finishImport(ctx, t, svc, testOwner, res); err != nil {
		t.Fatalf("process import: %v", err)
	}
	if _, err := svc.StartReindex(ctx, testOwner, res.Document.ID); err != nil {
		t.Fatalf("start reindex: %v", err)
	}

	doc, err := svc.CancelProcessing(ctx, testOwner, res.Document.ID)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if doc.Status != StatusReady {
		t.Errorf("status = %s, want ready after cancelling a reindex", doc.Status)
	}
	if doc.ErrorCode != nil {
		t.Errorf("error_code = %v, want nil", doc.ErrorCode)
	}
}

// 任务正在跑时取消：文档先落"取消中"，终态由 worker 停下后回调写。
// 不能在这里直接写 failed —— 处理可能刚好完成，两个状态会互相覆盖。
func TestCancelProcessingRunningMarksCancelling(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newTestService(1 << 20)

	res, err := svc.StartNoteImport(ctx, testOwner, NoteInput{Content: "# 跑着的\n\n正文。\n"})
	if err != nil {
		t.Fatalf("start note import: %v", err)
	}
	// 模拟消费端已经把任务领走。
	repo.tasks.items[0].Status = task.StatusRunning

	doc, err := svc.CancelProcessing(ctx, testOwner, res.Document.ID)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if doc.Status != StatusCancelling {
		t.Errorf("status = %s, want cancelling while the task is still running", doc.Status)
	}

	// 消费端停下后回调写终态。
	if err := svc.SettleCancelled(ctx, res.Document.ID, KindDocumentImport); err != nil {
		t.Fatalf("settle cancelled: %v", err)
	}
	settled, err := svc.Get(ctx, testOwner, res.Document.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if settled.Status != StatusFailed || settled.ErrorCode == nil || *settled.ErrorCode != "cancelled" {
		t.Errorf("settled = %s/%v, want failed/cancelled", settled.Status, settled.ErrorCode)
	}
}

// MarkProcessingFailed 是消费端在"确定不再重试"时调用的收尾：
// 码要写进文档，用户才能在详情页看到可读的原因。
func TestMarkProcessingFailedWritesCode(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	path := "documents/abc"
	doc := &Document{
		ID: 3, Title: "存储不可用", MIME: MIMEMarkdown, ContentHash: "feedface",
		SourceType: SourceFile, StoragePath: &path, Status: StatusPending,
	}
	repo.docs[3] = doc
	repo.nextID = 3
	store := newFakeStore()
	store.readErr = errors.New("dial tcp: connection refused")
	svc := NewService(repo, store, repo.tasks, nil, 1<<20, nil)

	// 真实路径是消费端跑 ProcessImport 失败后再调它，这里直接验证收尾效果。
	runErr := svc.ProcessImport(ctx, 3)
	if runErr == nil {
		t.Fatal("expected an error from a failing read")
	}
	if err := svc.MarkProcessingFailed(ctx, 3, runErr); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	if doc.Status != StatusFailed {
		t.Errorf("status = %s, want failed", doc.Status)
	}
	// 存储不可用必须与原文丢失区分：前者恢复 MinIO 就好，后者只能重新导入。
	if doc.ErrorCode == nil || *doc.ErrorCode != "storage_unavailable" {
		t.Errorf("error_code = %v, want storage_unavailable", doc.ErrorCode)
	}
	// 任务表用同一个映射：两处记的码不一致时，排查要在两份分类之间猜。
	if got := ErrorCode(runErr); got != "storage_unavailable" {
		t.Errorf("job error code = %q, want storage_unavailable", got)
	}
}

// 永久错误不该占满重试次数：消费端用 IsPermanent 提前收尾。
func TestIsPermanentClassifiesUnrecoverableErrors(t *testing.T) {
	permanent := []error{ErrUnsupportedType, ErrEmptyDocument, ErrNotUTF8, ErrInvalidMetadata, ErrSourceMissing, ErrNotFound}
	for _, err := range permanent {
		if !IsPermanent(err) {
			t.Errorf("%v should be treated as permanent", err)
		}
	}
	// 存储暂时不可用是可恢复的：恢复 MinIO 或网络之后重试就能成功。
	if IsPermanent(ErrStorageUnavailable) {
		t.Error("storage unavailable must stay retryable")
	}
}

// 重索引与导入是两条独立的重载路径，容易只改一条。
func TestStartReindexReturnsMessageID(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newTestService(1 << 20)

	res, err := svc.StartNoteImport(ctx, testOwner, NoteInput{Content: "# 标题\n\n正文。\n"})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if _, _, err := finishImport(ctx, t, svc, testOwner, res); err != nil {
		t.Fatalf("process import: %v", err)
	}
	before := len(repo.tasks.items)

	reindex, err := svc.StartReindex(ctx, testOwner, res.Document.ID)
	if err != nil {
		t.Fatalf("start reindex: %v", err)
	}
	if reindex.MessageID == "" {
		t.Fatal("reindex should also return a message id")
	}
	if len(repo.tasks.items) != before+1 || repo.tasks.items[before].Type != KindDocumentReindex {
		t.Fatalf("tasks = %v, want one more %s", repo.tasks.items, KindDocumentReindex)
	}
}
