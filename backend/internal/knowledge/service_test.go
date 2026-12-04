package knowledge

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestGetMissingDocument(t *testing.T) {
	svc, _, _ := newTestService(1 << 20)
	if _, err := svc.Get(context.Background(), testOwner, 42); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestListFilters(t *testing.T) {
	svc, _, _ := newTestService(1 << 20)
	ctx := context.Background()
	seeds := []NoteInput{
		{Content: "a 号", Collection: "工作", Tags: []string{"go"}},
		{Content: "b 号", Collection: "工作", Tags: []string{"检索"}},
		{Content: "c 号", Tags: []string{"go"}},
	}
	for _, seed := range seeds {
		if _, _, err := importNote(ctx, t, svc, testOwner, seed); err != nil {
			t.Fatalf("seed %q: %v", seed.Content, err)
		}
	}

	collection := "工作"
	docs, total, err := svc.List(ctx, testOwner, DocumentFilter{Collection: &collection}, 10, 0)
	if err != nil {
		t.Fatalf("filter by collection: %v", err)
	}
	if len(docs) != 2 || total != 2 {
		t.Errorf("collection filter = %d docs / total %d, want 2/2", len(docs), total)
	}

	tag := "go"
	docs, total, err = svc.List(ctx, testOwner, DocumentFilter{Tag: &tag}, 10, 0)
	if err != nil {
		t.Fatalf("filter by tag: %v", err)
	}
	if len(docs) != 2 || total != 2 {
		t.Errorf("tag filter = %d docs / total %d, want 2/2", len(docs), total)
	}

	status := StatusReady
	if _, total, err = svc.List(ctx, testOwner, DocumentFilter{Status: &status}, 10, 0); err != nil || total != 3 {
		t.Errorf("status filter total = %d err = %v, want 3", total, err)
	}

	// 两个条件同时生效，总数必须跟着收窄——否则前端算出来的页数是错的。
	docs, total, err = svc.List(ctx, testOwner, DocumentFilter{Collection: &collection, Tag: &tag}, 10, 0)
	if err != nil {
		t.Fatalf("combined filter: %v", err)
	}
	if len(docs) != 1 || total != 1 {
		t.Errorf("combined filter = %d docs / total %d, want 1/1", len(docs), total)
	}
}

func TestUpdateMetadata(t *testing.T) {
	svc, _, _ := newTestService(1 << 20)
	ctx := context.Background()
	doc, _, err := importNote(ctx, t, svc, testOwner, NoteInput{Content: "# 原标题\n\n正文。\n"})
	if err != nil {
		t.Fatalf("import: %v", err)
	}

	title, collection := "  新标题  ", "归档"
	tags := []string{"x", "x", "y"}
	updated, err := svc.Update(ctx, testOwner, doc.ID, UpdateInput{Title: &title, Collection: &collection, Tags: &tags})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Title != "新标题" {
		t.Errorf("title = %q, want 新标题", updated.Title)
	}
	if updated.Collection == nil || *updated.Collection != "归档" {
		t.Errorf("collection = %v, want 归档", updated.Collection)
	}
	if len(updated.Tags) != 2 || updated.Tags[0] != "x" || updated.Tags[1] != "y" {
		t.Errorf("tags = %v, want [x y]", updated.Tags)
	}

	// 空串 / 空数组是"清空"，不是"不改"。
	empty := ""
	cleared, err := svc.Update(ctx, testOwner, doc.ID, UpdateInput{Collection: &empty, Tags: &[]string{}})
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	if cleared.Collection != nil {
		t.Errorf("collection = %v, want nil after clearing", cleared.Collection)
	}
	if len(cleared.Tags) != 0 {
		t.Errorf("tags = %v, want empty after clearing", cleared.Tags)
	}
	// 标题没传，就不能被顺手改成空。
	if cleared.Title != "新标题" {
		t.Errorf("title = %q, untouched fields must keep their value", cleared.Title)
	}
}

func TestUpdateRejectsInvalidInput(t *testing.T) {
	svc, _, _ := newTestService(1 << 20)
	ctx := context.Background()
	doc, _, err := importNote(ctx, t, svc, testOwner, NoteInput{Content: "正文"})
	if err != nil {
		t.Fatalf("import: %v", err)
	}

	blank := "   "
	if _, err := svc.Update(ctx, testOwner, doc.ID, UpdateInput{Title: &blank}); !errors.Is(err, ErrInvalidMetadata) {
		t.Errorf("blank title: err = %v, want ErrInvalidMetadata", err)
	}
	if _, err := svc.Update(ctx, testOwner, doc.ID, UpdateInput{}); !errors.Is(err, ErrInvalidMetadata) {
		t.Errorf("empty patch: err = %v, want ErrInvalidMetadata", err)
	}
	title := "无所谓"
	if _, err := svc.Update(ctx, testOwner, 999, UpdateInput{Title: &title}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing document: err = %v, want ErrNotFound", err)
	}
}

func TestListClampsPaging(t *testing.T) {
	svc, _, _ := newTestService(1 << 20)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, _, err := importNote(ctx, t, svc, testOwner, NoteInput{Content: string(rune('a'+i)) + " 号笔记"}); err != nil {
			t.Fatalf("seed note %d: %v", i, err)
		}
	}

	docs, total, err := svc.List(ctx, testOwner, DocumentFilter{}, 0, -5)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 3 || len(docs) != 3 {
		t.Fatalf("total = %d, len = %d, want 3/3", total, len(docs))
	}

	docs, _, err = svc.List(ctx, testOwner, DocumentFilter{}, 2, 1)
	if err != nil {
		t.Fatalf("List page 2: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("limit 2 returned %d docs", len(docs))
	}
}

func TestListChunksMissingDocument(t *testing.T) {
	svc, _, _ := newTestService(1 << 20)
	if _, _, err := svc.ListChunks(context.Background(), testOwner, 7, 10, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestClampPaging(t *testing.T) {
	cases := []struct{ limit, offset, wantLimit, wantOffset int }{
		{0, 0, defaultPageSize, 0},
		{-1, -1, defaultPageSize, 0},
		{maxPageSize + 1, 0, maxPageSize, 0},
		{5, 10, 5, 10},
	}
	for _, c := range cases {
		gotLimit, gotOffset := ClampPaging(c.limit, c.offset)
		if gotLimit != c.wantLimit || gotOffset != c.wantOffset {
			t.Errorf("ClampPaging(%d,%d) = (%d,%d), want (%d,%d)",
				c.limit, c.offset, gotLimit, gotOffset, c.wantLimit, c.wantOffset)
		}
	}
}

func TestDeleteRemovesDocumentChunksAndFile(t *testing.T) {
	svc, repo, store := newTestService(1 << 20)
	doc, _, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "a.md",
		Content:  strings.NewReader("# 标题\n\n正文。\n"),
	})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	path := *doc.StoragePath

	if err := svc.Delete(context.Background(), testOwner, doc.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(repo.docs) != 0 {
		t.Errorf("documents = %d, want 0", len(repo.docs))
	}
	if len(repo.chunks[doc.ID]) != 0 {
		t.Errorf("chunks left behind: %d", len(repo.chunks[doc.ID]))
	}
	if _, ok := store.files[path]; ok {
		t.Error("stored file must be removed after the row is gone")
	}
	if len(store.removed) != 1 {
		t.Errorf("removed = %v, want exactly one path", store.removed)
	}
}

func TestDeleteMissingDocument(t *testing.T) {
	svc, _, _ := newTestService(1 << 20)
	if err := svc.Delete(context.Background(), testOwner, 42); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// 删库成功、删文件失败：用户看到的是"已删除"，所以不能回滚也不能报错，
// 只留一条 warn。这里断言"不报错且文件仍在"，正是为了让这个取舍可见。
func TestDeleteSucceedsWhenFileRemovalFails(t *testing.T) {
	svc, repo, store := newTestService(1 << 20)
	doc, _, err := importFile(context.Background(), t, svc, testOwner, FileInput{
		Filename: "a.md",
		Content:  strings.NewReader("# 标题\n\n正文。\n"),
	})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	store.removeErr = errors.New("permission denied")

	if err := svc.Delete(context.Background(), testOwner, doc.ID); err != nil {
		t.Fatalf("delete must not fail: %v", err)
	}
	if len(repo.docs) != 0 {
		t.Error("row must stay deleted even when the file cannot be removed")
	}
	if _, ok := store.files[*doc.StoragePath]; !ok {
		t.Error("file should still exist; removal failed")
	}
}
