package knowledge

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/luo303/mindos/backend/internal/platform"
)

func TestImportFileMarkdown(t *testing.T) {
	svc, repo, store := newTestService(1 << 20)
	text := "# 标题\n\n第一段内容。\n\n## 小节\n\n第二段内容。\n"

	doc, _, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "guide.md",
		Content:  strings.NewReader(text),
	})
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}

	if doc.Title != "guide" {
		t.Errorf("Title = %q, want guide", doc.Title)
	}
	if doc.SourceType != SourceFile || doc.MIME != MIMEMarkdown {
		t.Errorf("unexpected type/mime: %s/%s", doc.SourceType, doc.MIME)
	}
	if doc.Status != StatusReady {
		t.Errorf("Status = %q, want ready", doc.Status)
	}
	if doc.SizeBytes != int64(len(text)) {
		t.Errorf("SizeBytes = %d, want %d", doc.SizeBytes, len(text))
	}
	if doc.StoragePath == nil || *doc.StoragePath == "" {
		t.Fatal("file import must record storage_path")
	}
	if doc.Content != nil {
		t.Error("file import should not copy body into documents.content")
	}
	if doc.ContentHash != platform.ContentHash([]byte(text)) {
		t.Error("content hash must be SHA-256 of the raw bytes")
	}

	chunks := repo.chunks[doc.ID]
	if len(chunks) != doc.ChunkCount || len(chunks) == 0 {
		t.Fatalf("chunk_count = %d, stored chunks = %d", doc.ChunkCount, len(chunks))
	}
	runes := []rune(text)
	for i, c := range chunks {
		if c.DocumentID != doc.ID {
			t.Errorf("chunk %d document_id = %d", i, c.DocumentID)
		}
		if c.Seq != i {
			t.Errorf("chunk %d seq = %d", i, c.Seq)
		}
		if got := string(runes[c.StartOffset:c.EndOffset]); got != c.Content {
			t.Errorf("chunk %d offsets do not map back to text", i)
		}
	}
	// 第二段应挂在"小节"这个标题下。
	last := chunks[len(chunks)-1]
	if last.Heading == nil || *last.Heading != "小节" {
		t.Errorf("last chunk heading = %v, want 小节", last.Heading)
	}
	if len(store.files) != 1 {
		t.Errorf("expected exactly one stored file, got %d", len(store.files))
	}
}

func TestImportFileRejectsUnsupportedType(t *testing.T) {
	svc, _, store := newTestService(1 << 20)

	_, _, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "slides.pdf",
		Content:  strings.NewReader("%PDF-1.4"),
	})
	if !errors.Is(err, ErrUnsupportedType) {
		t.Fatalf("err = %v, want ErrUnsupportedType", err)
	}
	if len(store.files) != 0 {
		t.Fatal("unsupported file must not be stored")
	}
}

func TestImportFileRejectsNonUTF8AndEmpty(t *testing.T) {
	svc, _, store := newTestService(1 << 20)
	ctx := context.Background()

	if _, _, err := importFile(ctx, t, svc, testOwner, FileInput{
		Filename: "binary.md",
		Content:  bytes.NewReader([]byte{0xff, 0xfe, 0x00}),
	}); !errors.Is(err, ErrNotUTF8) {
		t.Fatalf("non-UTF8 err = %v, want ErrNotUTF8", err)
	}

	if _, _, err := importFile(ctx, t, svc, testOwner, FileInput{
		Filename: "empty.txt",
		Content:  strings.NewReader(" \n\n\t\n"),
	}); !errors.Is(err, ErrEmptyDocument) {
		t.Fatalf("empty err = %v, want ErrEmptyDocument", err)
	}

	if len(store.files) != 0 {
		t.Fatal("invalid documents must not be stored")
	}
}

func TestImportFileRejectsOversizedFile(t *testing.T) {
	svc, _, store := newTestService(8)

	_, _, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "big.txt",
		Content:  strings.NewReader("123456789"),
	})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if len(store.files) != 0 {
		t.Fatal("oversized file must not be stored")
	}

	// 恰好等于上限应当通过：读 limit+1 字节再判断，不能把边界值误判成超限。
	if _, _, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "exact.txt",
		Content:  strings.NewReader("12345678"),
	}); err != nil {
		t.Fatalf("exact-limit file should be accepted: %v", err)
	}
}

func TestImportFileRemovesFileWhenPersistFails(t *testing.T) {
	svc, repo, store := newTestService(1 << 20)
	repo.createErr = errors.New("insert chunks failed")

	_, _, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "note.md",
		Content:  strings.NewReader("# 标题\n\n正文。\n"),
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if len(store.removed) != 1 {
		t.Fatalf("stored file should be cleaned up, removed = %v", store.removed)
	}
	if len(store.files) != 0 {
		t.Fatal("storage should be empty after rollback")
	}
}

// 第二次导入相同内容时文件已在盘上（Reused=true），写入会撞唯一索引。
//
// Phase 4 这里断言的是"把 409 抛出去、但不删文件"；Phase 5 起撞索引等于
// 幂等命中，所以正确结果是返回既有文档。文件仍然不能删——它属于第一条文档。
func TestImportReusedFileBecomesIdempotentHit(t *testing.T) {
	svc, repo, store := newTestService(1 << 20)
	content := "# 标题\n\n正文。\n"

	first, existed, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "first.md",
		Content:  strings.NewReader(content),
	})
	if err != nil || existed {
		t.Fatalf("first import: existed=%v err=%v", existed, err)
	}

	second, existed, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "second.md",
		Content:  strings.NewReader(content),
	})
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if !existed {
		t.Error("second import must be an idempotent hit")
	}
	if second.ID != first.ID {
		t.Errorf("second import id = %d, want %d", second.ID, first.ID)
	}
	if len(repo.docs) != 1 {
		t.Errorf("documents = %d, want 1", len(repo.docs))
	}
	if len(store.removed) != 0 {
		t.Fatalf("reused file belongs to the earlier document and must not be removed: %v", store.removed)
	}
	if len(store.files) != 1 {
		t.Fatalf("stored files = %d, want 1", len(store.files))
	}
}

func TestImportNoteDerivesTitleAndStoresContent(t *testing.T) {
	svc, repo, store := newTestService(1 << 20)
	content := "# 会议纪要\n\n下周交付。\n"

	doc, _, err := importNote(context.Background(), t, svc, testOwner, NoteInput{Content: content})
	if err != nil {
		t.Fatalf("ImportNote: %v", err)
	}
	if doc.Title != "会议纪要" {
		t.Errorf("Title = %q, want 会议纪要", doc.Title)
	}
	if doc.Content == nil || *doc.Content != content {
		t.Error("note content must be stored in documents.content")
	}
	if doc.StoragePath != nil {
		t.Error("note should not create a file on disk")
	}
	if len(store.files) != 0 {
		t.Error("note must not touch the file store")
	}
	if len(repo.chunks[doc.ID]) == 0 {
		t.Error("note must also be chunked")
	}

	// 显式标题优先于正文首行。
	doc2, _, err := importNote(context.Background(), t, svc, testOwner, NoteInput{
		Title:   "自定义标题",
		Content: "完全不同的正文。",
	})
	if err != nil {
		t.Fatalf("ImportNote with title: %v", err)
	}
	if doc2.Title != "自定义标题" {
		t.Errorf("Title = %q, want 自定义标题", doc2.Title)
	}
}

func TestImportNoteRejectsEmptyAndOversized(t *testing.T) {
	svc, _, _ := newTestService(4)
	ctx := context.Background()

	if _, _, err := importNote(ctx, t, svc, testOwner, NoteInput{Content: "   \n"}); !errors.Is(err, ErrEmptyDocument) {
		t.Fatalf("empty note err = %v, want ErrEmptyDocument", err)
	}
	if _, _, err := importNote(ctx, t, svc, testOwner, NoteInput{Content: "五个字符"}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized note err = %v, want ErrTooLarge", err)
	}
}

func TestImportStripsBOMAndKeepsOffsets(t *testing.T) {
	svc, repo, _ := newTestService(1 << 20)
	content := "\ufeff# 标题\n\n正文。\n"

	doc, _, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "bom.md",
		Content:  strings.NewReader(content),
	})
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}

	chunks := repo.chunks[doc.ID]
	if strings.HasPrefix(chunks[0].Content, "\ufeff") {
		t.Fatal("BOM must not leak into chunk content")
	}
	// 第一个分块从 0 开始，指向去掉 BOM 后的文本；
	// 若 BOM 被当作正文，偏移会整体后移一个码点。
	if chunks[0].StartOffset != 0 {
		t.Fatalf("first chunk start = %d, want 0", chunks[0].StartOffset)
	}
	cleaned := []rune(strings.TrimPrefix(content, "\ufeff"))
	if got := string(cleaned[chunks[0].StartOffset:chunks[0].EndOffset]); got != chunks[0].Content {
		t.Fatalf("offsets do not map back after BOM strip")
	}
}

// 分类与标签在入库前被规整：去空白、去重、丢空项，保持输入顺序。
func TestImportStoresCollectionAndTags(t *testing.T) {
	svc, _, _ := newTestService(1 << 20)
	doc, _, err := importNote(context.Background(), t, svc, testOwner, NoteInput{
		Content:    "# 带标签\n\n正文。\n",
		Collection: "  工作  ",
		Tags:       []string{" go ", "go", "", "检索"},
	})
	if err != nil {
		t.Fatalf("ImportNote: %v", err)
	}
	if doc.Collection == nil || *doc.Collection != "工作" {
		t.Fatalf("collection = %v, want 工作", doc.Collection)
	}
	if len(doc.Tags) != 2 || doc.Tags[0] != "go" || doc.Tags[1] != "检索" {
		t.Fatalf("tags = %v, want [go 检索]", doc.Tags)
	}
}

func TestImportRejectsInvalidMetadata(t *testing.T) {
	svc, _, _ := newTestService(1 << 20)
	manyTags := make([]string, maxTagsPerDocument+1)
	for i := range manyTags {
		manyTags[i] = string(rune('a'+i%26)) + string(rune('0'+i/26))
	}

	cases := []struct {
		name string
		in   NoteInput
	}{
		{"tag 带逗号", NoteInput{Content: "正文", Tags: []string{"a,b"}}},
		{"tag 超长", NoteInput{Content: "正文", Tags: []string{strings.Repeat("好", maxTagRunes+1)}}},
		{"tag 过多", NoteInput{Content: "正文", Tags: manyTags}},
		{"分类超长", NoteInput{Content: "正文", Collection: strings.Repeat("类", maxCollectionRunes+1)}},
	}
	for _, c := range cases {
		if _, _, err := importNote(context.Background(), t, svc, testOwner, c.in); !errors.Is(err, ErrInvalidMetadata) {
			t.Errorf("%s: err = %v, want ErrInvalidMetadata", c.name, err)
		}
	}
}

// 幂等导入：同样的内容再传一次，返回既有文档，不建第二条记录、不产生第二份文件。
func TestImportFileIsIdempotent(t *testing.T) {
	svc, repo, store := newTestService(1 << 20)
	text := "# 标题\n\n同一份内容。\n"

	first, existed, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "a.md",
		Content:  strings.NewReader(text),
	})
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	if existed {
		t.Error("first import must not be reported as existing")
	}
	firstChunks := len(repo.chunks[first.ID])

	// 第二次用不同的文件名，但内容一致：标题不能因此被改写。
	second, existed, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "b.md",
		Content:  strings.NewReader(text),
	})
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if !existed {
		t.Error("second import must report existed=true")
	}
	if second.ID != first.ID {
		t.Errorf("second import returned id %d, want existing id %d", second.ID, first.ID)
	}
	if second.Title != first.Title {
		t.Errorf("existing document title changed to %q", second.Title)
	}
	if len(repo.docs) != 1 {
		t.Errorf("documents = %d, want 1", len(repo.docs))
	}
	if got := len(repo.chunks[first.ID]); got != firstChunks {
		t.Errorf("chunks = %d, want %d (duplicate must not re-split)", got, firstChunks)
	}
	if len(store.files) != 1 {
		t.Errorf("stored files = %d, want 1", len(store.files))
	}
	// 最要紧的一条：既有文档的原文不能被"补偿清理"删掉。
	if len(store.removed) != 0 {
		t.Errorf("duplicate import removed files: %v", store.removed)
	}
}

// 库里已有记录、但盘上文件丢了（例如手工删了 storage 目录）：
// 这次 Save 会真的写一份新文件，随后的冲突分支仍然不能删它——
// 那条既有文档此刻正指着这个路径。
func TestImportFileDuplicateKeepsRewrittenFile(t *testing.T) {
	svc, _, store := newTestService(1 << 20)
	text := "# 标题\n\n原文。\n"

	first, _, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "a.md",
		Content:  strings.NewReader(text),
	})
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	store.files = map[string][]byte{} // 模拟原文丢失

	if _, existed, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "a.md",
		Content:  strings.NewReader(text),
	}); err != nil || !existed {
		t.Fatalf("second import: existed=%v err=%v", existed, err)
	}

	if len(store.removed) != 0 {
		t.Errorf("duplicate import removed the rewritten file: %v", store.removed)
	}
	if _, ok := store.files[*first.StoragePath]; !ok {
		t.Error("rewritten file must stay on disk for the existing document")
	}
}

// 笔记与文件共用同一条幂等规则：内容相同就是同一条记录。
func TestImportNoteIsIdempotent(t *testing.T) {
	svc, repo, _ := newTestService(1 << 20)
	content := "# 会议记录\n\n结论：先做幂等。\n"

	first, existed, err := importNote(context.Background(), t, svc, testOwner, NoteInput{Content: content})
	if err != nil || existed {
		t.Fatalf("first note: existed=%v err=%v", existed, err)
	}

	second, existed, err := importNote(context.Background(), t, svc, testOwner, NoteInput{
		Title:   "另一个标题",
		Content: content,
	})
	if err != nil {
		t.Fatalf("second note: %v", err)
	}
	if !existed || second.ID != first.ID {
		t.Errorf("second note = id %d existed=%v, want id %d existed=true", second.ID, existed, first.ID)
	}
	if len(repo.docs) != 1 {
		t.Errorf("documents = %d, want 1", len(repo.docs))
	}
}

// TestStartImportEnqueuesThenProcesses 覆盖 Phase 6 确立的"受理与执行分离"：
// StartFileImport 只写 pending 文档与任务，分块要等 ProcessImport 才出现。
//
// 这个用例是后续异步化的地基——如果受理阶段就把分块写了，"异步"只是换了个
// 调用位置，任务表也失去意义。
func TestStartImportEnqueuesThenProcesses(t *testing.T) {
	svc, repo, _ := newTestService(1 << 20)
	ctx := context.Background()

	res, err := svc.StartFileImport(ctx, testOwner, FileInput{
		Filename: "note.md",
		Content:  strings.NewReader("# 标题\n\n正文内容。\n"),
	})
	if err != nil {
		t.Fatalf("StartFileImport: %v", err)
	}
	if res.Existed {
		t.Fatal("first import should not be treated as existing")
	}
	if res.MessageID == "" {
		t.Fatal("a message should be enqueued for the new document")
	}
	if res.Document.Status != StatusPending {
		t.Errorf("status = %s, want pending", res.Document.Status)
	}
	if res.Document.ChunkCount != 0 {
		t.Errorf("chunk_count = %d, want 0 before processing", res.Document.ChunkCount)
	}
	if len(repo.tasks.items) != 1 || repo.tasks.items[0].Type != KindDocumentImport {
		t.Fatalf("enqueued tasks = %v, want one %s", repo.tasks.items, KindDocumentImport)
	}
	// 任务必须指向刚建好的文档，否则消费端不知道该处理谁。
	if got := repo.tasks.items[0].TargetID; got != res.Document.ID {
		t.Errorf("task target_id = %d, want %d", got, res.Document.ID)
	}

	// 执行阶段：真实运行时由 worker 调用，这里直接调，避免测试依赖轮询时间。
	if err := svc.ProcessImport(ctx, res.Document.ID); err != nil {
		t.Fatalf("ProcessImport: %v", err)
	}
	done, err := svc.Get(ctx, testOwner, res.Document.ID)
	if err != nil {
		t.Fatalf("get document: %v", err)
	}
	if done.Status != StatusReady {
		t.Errorf("status = %s, want ready after processing", done.Status)
	}
	if done.ChunkCount == 0 {
		t.Error("processing should write chunks")
	}
}

// 受理要返回消息编号：前端的"已受理，正在后台解析"提示靠它追踪，
// 空编号等于告诉用户"我收下了但不知道收的是什么"。
func TestStartImportReturnsMessageID(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newTestService(1 << 20)

	res, err := svc.StartNoteImport(ctx, testOwner, NoteInput{Content: "# 叫醒\n\n正文。\n"})
	if err != nil {
		t.Fatalf("start note import: %v", err)
	}
	if res.MessageID == "" {
		t.Fatal("message id should be returned to the caller")
	}
	if len(repo.tasks.items) != 1 || repo.tasks.items[0].Type != KindDocumentImport {
		t.Fatalf("tasks = %v, want one %s", repo.tasks.items, KindDocumentImport)
	}
}
