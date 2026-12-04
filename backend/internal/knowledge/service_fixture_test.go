package knowledge

import (
	"context"
	"fmt"
	"io/fs"
	"testing"

	"github.com/luo303/mindos/backend/internal/platform"
)

const testOwner int64 = 1

// fakeStore 记录落盘与删除，用于验证失败补偿。
type fakeStore struct {
	files     map[string][]byte
	readErr   error // 非 fs.ErrNotExist 的读失败：用于模拟"存储暂时不可用"
	removeErr error
	removed   []string
}

func newFakeStore() *fakeStore {
	return &fakeStore{files: map[string][]byte{}}
}

func (f *fakeStore) Save(_ context.Context, data []byte) (platform.SavedFile, error) {
	hash := platform.ContentHash(data)
	path := "documents/" + hash
	if _, ok := f.files[path]; !ok {
		f.files[path] = append([]byte(nil), data...)
		return platform.SavedFile{RelPath: path, Hash: hash, Size: int64(len(data))}, nil
	}
	return platform.SavedFile{RelPath: path, Hash: hash, Size: int64(len(data)), Reused: true}, nil
}

func (f *fakeStore) Read(_ context.Context, relPath string) ([]byte, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	data, ok := f.files[relPath]
	if !ok {
		return nil, fmt.Errorf("read %s: %w", relPath, fs.ErrNotExist)
	}
	return append([]byte(nil), data...), nil
}

func (f *fakeStore) Remove(_ context.Context, relPath string) error {
	f.removed = append(f.removed, relPath)
	if f.removeErr != nil {
		return f.removeErr
	}
	delete(f.files, relPath)
	return nil
}

func newTestService(maxUploadBytes int64) (*Service, *fakeRepo, *fakeStore) {
	repo, store := newFakeRepo(), newFakeStore()
	return NewService(repo, store, repo.tasks, nil, maxUploadBytes, nil), repo, store
}

// 下面三个 helper 模拟"任务已受理、worker 立刻跑完"。
//
// 测试要断言的是业务结果，不是调度过程——调度由 job 包与 worker 自己的用例覆盖。
// 把两步拼在这里，既避免每个用例重复写 Start + Process，也让"服务层只有两段"
// 这个事实在测试里保持一致：不再有"同步导入"这条平行路径可走。
func importFile(ctx context.Context, t *testing.T, svc *Service, ownerID int64, in FileInput) (*Document, bool, error) {
	t.Helper()
	res, err := svc.StartFileImport(ctx, ownerID, in)
	if err != nil {
		return nil, false, err
	}
	if res.Existed {
		return res.Document, true, nil
	}
	return finishImport(ctx, t, svc, ownerID, res)
}

func importNote(ctx context.Context, t *testing.T, svc *Service, ownerID int64, in NoteInput) (*Document, bool, error) {
	t.Helper()
	res, err := svc.StartNoteImport(ctx, ownerID, in)
	if err != nil {
		return nil, false, err
	}
	if res.Existed {
		return res.Document, true, nil
	}
	return finishImport(ctx, t, svc, ownerID, res)
}

// finishImport 跑执行段并读回最终状态。
func finishImport(ctx context.Context, t *testing.T, svc *Service, ownerID int64, res *ImportResult) (*Document, bool, error) {
	t.Helper()
	if err := svc.ProcessImport(ctx, res.Document.ID); err != nil {
		return nil, false, err
	}
	// 真实路径里任务终态由消费端写。测试要模拟"整条链路跑完"，
	// 就得有人把这条任务收掉，否则后续重索引会撞唯一索引。
	if ft, ok := svc.tasks.(*fakeTasks); ok {
		ft.completeFor(res.Document.ID)
	}
	doc, err := svc.Get(ctx, ownerID, res.Document.ID)
	if err != nil {
		return nil, false, err
	}
	return doc, false, nil
}
