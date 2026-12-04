package knowledge

import (
	"context"
	"strconv"
	"time"

	"github.com/luo303/mindos/backend/internal/task"
)

// fakeRepo 在内存中模拟 Service 使用的文档与任务操作。
type fakeRepo struct {
	docs       map[int64]*Document
	chunks     map[int64][]Chunk
	hashIndex  map[string]int64
	nextID     int64
	createErr  error
	replaceErr error
	// 使用全局递增的分块 ID，模拟重索引后旧 ID 失效。
	nextChunkID int64
	// 与 Service 共用同一份任务状态。
	tasks *fakeTasks
}

func (f *fakeRepo) assignChunkIDs(chunks []Chunk) {
	for i := range chunks {
		f.nextChunkID++
		chunks[i].ID = f.nextChunkID
	}
}

type fakeTasks struct {
	items  []*task.Task
	nextID int64
}

func (f *fakeTasks) add(kind string, documentID int64) *task.Task {
	f.nextID++
	t := &task.Task{
		ID:         f.nextID,
		Type:       kind,
		TargetType: task.TargetDocument,
		TargetID:   documentID,
		Status:     task.StatusPending,
	}
	f.items = append(f.items, t)
	return t
}

func (f *fakeTasks) ListActive(_ context.Context, targetType string, targetID int64) ([]task.Task, error) {
	out := make([]task.Task, 0, 2)
	for _, t := range f.items {
		if t.TargetType != targetType || t.TargetID != targetID {
			continue
		}
		if t.Status == task.StatusPending || t.Status == task.StatusRunning {
			out = append(out, *t)
		}
	}
	return out, nil
}

func (f *fakeTasks) CancelPending(_ context.Context, id int64) (bool, error) {
	for _, t := range f.items {
		if t.ID != id {
			continue
		}
		// 只有 pending 能被抢到：running 说明消费端已经领走，
		// 与真实实现的"条件更新影响 0 行"行为一致。
		if t.Status != task.StatusPending {
			return false, nil
		}
		t.Status = task.StatusCancelled
		return true, nil
	}
	return false, nil
}

// completeFor 模拟消费端把该文档的活跃任务跑完。
//
// 这一步在真实系统里由 dispatch 的消费端写，不在 service 里——
// 但测试要在"处理已完成"之后继续排新任务，必须有人把上一条收掉，
// 否则会撞"同一文档只能有一个未完成任务"的唯一索引。
func (f *fakeTasks) completeFor(documentID int64) {
	for _, t := range f.items {
		if t.TargetID == documentID && t.Status == task.StatusPending {
			t.Status = task.StatusSucceeded
		}
	}
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		docs:      map[int64]*Document{},
		chunks:    map[int64][]Chunk{},
		hashIndex: map[string]int64{},
		tasks:     &fakeTasks{},
	}
}

func (f *fakeRepo) CreateWithTask(_ context.Context, doc *Document, kind string) (string, error) {
	if f.createErr != nil {
		return "", f.createErr
	}
	// 模拟数据库对内容哈希的唯一性检查。
	if _, dup := f.hashIndex[doc.ContentHash]; dup {
		return "", ErrDuplicate
	}
	f.nextID++
	doc.ID = f.nextID
	doc.ChunkCount = 0
	doc.CreatedAt = time.Now().UTC()
	doc.UpdatedAt = doc.CreatedAt
	stored := *doc
	f.docs[doc.ID] = &stored
	f.hashIndex[doc.ContentHash] = doc.ID
	f.chunks[doc.ID] = nil
	f.tasks.add(kind, doc.ID)
	return "msg-" + strconv.FormatInt(doc.ID, 10), nil
}

func (f *fakeRepo) FinishImport(_ context.Context, documentID int64, chunks []Chunk, enqueueEmbed bool) error {
	if f.replaceErr != nil {
		return f.replaceErr
	}
	doc, ok := f.docs[documentID]
	if !ok {
		return ErrNotFound
	}
	f.assignChunkIDs(chunks)
	for i := range chunks {
		chunks[i].DocumentID = documentID
	}
	f.chunks[documentID] = append([]Chunk(nil), chunks...)
	doc.ChunkCount = len(chunks)
	doc.Status = StatusReady
	doc.EmbeddedChunks = 0
	if enqueueEmbed {
		doc.EmbedStatus = EmbedStatusPending
		f.tasks.add(KindDocumentEmbed, documentID)
	} else {
		doc.EmbedStatus = EmbedStatusSkipped
		code := EmbedNotConfiguredCode
		doc.EmbedErrorCode = &code
	}
	doc.UpdatedAt = time.Now().UTC()
	// 任务成功状态由调用测试中的 worker 写入。
	return nil
}

// MarkIndexingWithTask 模拟真实数据库拒绝重复的活跃重索引任务。
func (f *fakeRepo) MarkIndexingWithTask(_ context.Context, _, documentID int64, kind string) (string, error) {
	doc, ok := f.docs[documentID]
	if !ok {
		return "", ErrNotFound
	}
	for _, t := range f.tasks.items {
		if t.TargetID != documentID {
			continue
		}
		if t.Status == task.StatusPending || t.Status == task.StatusRunning {
			return "", ErrDuplicate
		}
	}
	doc.Status = StatusIndexing
	f.tasks.add(kind, documentID)
	return "msg-" + strconv.FormatInt(int64(len(f.tasks.items)), 10), nil
}

// MarkCancelling 复刻"取消中"这个中间态。
func (f *fakeRepo) MarkCancelling(_ context.Context, documentID int64) error {
	doc, ok := f.docs[documentID]
	if !ok {
		return ErrNotFound
	}
	doc.Status = StatusCancelling
	return nil
}

// MarkReady 复刻"重索引取消后退回 ready"。
func (f *fakeRepo) MarkReady(_ context.Context, documentID int64) error {
	doc, ok := f.docs[documentID]
	if !ok {
		return ErrNotFound
	}
	doc.Status = StatusReady
	doc.ErrorCode = nil
	doc.ErrorMessage = nil
	return nil
}

// MarkFailed 复刻"写失败状态与原因"。
func (f *fakeRepo) MarkFailed(_ context.Context, documentID int64, code, message string) error {
	doc, ok := f.docs[documentID]
	if !ok {
		return ErrNotFound
	}
	doc.Status = StatusFailed
	doc.ErrorCode = &code
	doc.ErrorMessage = &message
	return nil
}

// MarkEmbedRunning 复刻"向量化进行中"。
func (f *fakeRepo) MarkEmbedRunning(_ context.Context, documentID int64) error {
	doc, ok := f.docs[documentID]
	if !ok {
		return ErrNotFound
	}
	doc.EmbedStatus = EmbedStatusRunning
	return nil
}

// MarkEmbedFailed 复刻"只写向量状态，不动文档状态"——这是与 MarkFailed 的分界。
func (f *fakeRepo) MarkEmbedFailed(_ context.Context, documentID int64, code, message string) error {
	doc, ok := f.docs[documentID]
	if !ok {
		return ErrNotFound
	}
	doc.EmbedStatus = EmbedStatusFailed
	doc.EmbedErrorCode = &code
	doc.EmbedErrorMessage = &message
	return nil
}

// MarkEmbedPendingWithTask 复刻"置 pending + 排任务"，并模拟唯一索引去重。
func (f *fakeRepo) MarkEmbedPendingWithTask(_ context.Context, _, documentID int64, kind string) (string, error) {
	doc, ok := f.docs[documentID]
	if !ok {
		return "", ErrNotFound
	}
	for _, t := range f.tasks.items {
		if t.TargetID == documentID && t.Type == kind &&
			(t.Status == task.StatusPending || t.Status == task.StatusRunning) {
			return "", ErrDuplicate
		}
	}
	doc.EmbedStatus = EmbedStatusPending
	f.tasks.add(kind, documentID)
	return "msg-embed-" + strconv.FormatInt(documentID, 10), nil
}

// ListChunkSources 返回 id 与正文，供重算向量使用。
func (f *fakeRepo) ListChunkSources(_ context.Context, documentID int64) ([]ChunkSource, error) {
	out := make([]ChunkSource, 0, len(f.chunks[documentID]))
	for _, c := range f.chunks[documentID] {
		out = append(out, ChunkSource{ID: c.ID, Seq: c.Seq, Content: c.Content})
	}
	return out, nil
}

// SaveEmbeddings 复刻新鲜度闸门：id 不在当前分块集合里就返回 ErrStaleChunks。
func (f *fakeRepo) SaveEmbeddings(_ context.Context, documentID int64, model string, dimensions int, vectors []ChunkVector) error {
	doc, ok := f.docs[documentID]
	if !ok {
		return ErrNotFound
	}
	existing := map[int64]bool{}
	for _, c := range f.chunks[documentID] {
		existing[c.ID] = true
	}
	for _, v := range vectors {
		if !existing[v.ID] {
			return ErrStaleChunks
		}
	}
	doc.EmbedStatus = EmbedStatusDone
	doc.EmbedModel = &model
	doc.EmbedDimensions = &dimensions
	doc.EmbeddedChunks = len(vectors)
	return nil
}

// ListEmbedCandidates 复刻回填的候选条件（含"模型不同也算候选"）。
func (f *fakeRepo) ListEmbedCandidates(_ context.Context, _ int64, model string, limit int) ([]int64, error) {
	out := make([]int64, 0, limit)
	for id := int64(1); id <= f.nextID; id++ {
		doc, ok := f.docs[id]
		if !ok || !embedCandidateDoc(doc, model) {
			continue
		}
		out = append(out, id)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// CountEmbedCandidates 与 ListEmbedCandidates 共用同一个判据。
func (f *fakeRepo) CountEmbedCandidates(_ context.Context, _ int64, model string) (int64, error) {
	var total int64
	for id := int64(1); id <= f.nextID; id++ {
		if doc, ok := f.docs[id]; ok && embedCandidateDoc(doc, model) {
			total++
		}
	}
	return total, nil
}

// embedCandidateDoc 与真实仓储的 WHERE 条件一一对应：ready、有分块、
// 且（未 done 或模型不一致）。
func embedCandidateDoc(doc *Document, model string) bool {
	if doc.Status != StatusReady || doc.ChunkCount == 0 {
		return false
	}
	if doc.EmbedStatus != EmbedStatusDone {
		return true
	}
	return doc.EmbedModel == nil || *doc.EmbedModel != model
}

func (f *fakeRepo) GetByContentHash(_ context.Context, _ int64, hash string) (*Document, error) {
	id, ok := f.hashIndex[hash]
	if !ok {
		return nil, ErrNotFound
	}
	return f.GetInternal(context.Background(), id)
}

func (f *fakeRepo) Get(_ context.Context, _, id int64) (*Document, error) {
	return f.GetInternal(context.Background(), id)
}

// GetInternal 与真实仓储一样不校验归属：只有异步链路会走它。
func (f *fakeRepo) GetInternal(_ context.Context, id int64) (*Document, error) {
	doc, ok := f.docs[id]
	if !ok {
		return nil, ErrNotFound
	}
	return doc, nil
}

func (f *fakeRepo) List(_ context.Context, _ int64, filter DocumentFilter, limit, offset int) ([]Document, error) {
	var out []Document
	for id := int64(1); id <= f.nextID; id++ {
		if doc, ok := f.docs[id]; ok && documentMatches(doc, filter) {
			out = append(out, *doc)
		}
	}
	if offset >= len(out) {
		return nil, nil
	}
	out = out[offset:]
	if limit < len(out) {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeRepo) Count(_ context.Context, _ int64, filter DocumentFilter) (int64, error) {
	var total int64
	for id := int64(1); id <= f.nextID; id++ {
		if doc, ok := f.docs[id]; ok && documentMatches(doc, filter) {
			total++
		}
	}
	return total, nil
}

// documentMatches 复刻仓储的 WHERE 条件，让筛选在单测里也能验收。
func documentMatches(doc *Document, filter DocumentFilter) bool {
	if filter.Collection != nil {
		if doc.Collection == nil || *doc.Collection != *filter.Collection {
			return false
		}
	}
	if filter.Tag != nil {
		found := false
		for _, tag := range doc.Tags {
			if tag == *filter.Tag {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if filter.Status != nil && doc.Status != *filter.Status {
		return false
	}
	return true
}

func (f *fakeRepo) Update(_ context.Context, _, id int64, patch DocumentPatch) error {
	doc, ok := f.docs[id]
	if !ok {
		return ErrNotFound
	}
	if patch.Title != nil {
		doc.Title = *patch.Title
	}
	if patch.Collection != nil {
		if *patch.Collection == "" {
			doc.Collection = nil
		} else {
			collection := *patch.Collection
			doc.Collection = &collection
		}
	}
	if patch.Tags != nil {
		doc.Tags = *patch.Tags
	}
	doc.UpdatedAt = time.Now().UTC()
	return nil
}

func (f *fakeRepo) ListChunks(_ context.Context, _, documentID int64, limit, offset int) ([]Chunk, error) {
	out := f.chunks[documentID]
	if offset >= len(out) {
		return nil, nil
	}
	out = out[offset:]
	if limit < len(out) {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeRepo) CountChunks(_ context.Context, _, documentID int64) (int64, error) {
	return int64(len(f.chunks[documentID])), nil
}

func (f *fakeRepo) Delete(_ context.Context, _, id int64) error {
	doc, ok := f.docs[id]
	if !ok {
		return ErrNotFound
	}
	delete(f.chunks, id)
	delete(f.hashIndex, doc.ContentHash)
	delete(f.docs, id)
	return nil
}

func (f *fakeRepo) StoragePathRefs(_ context.Context, storagePath string) (int64, error) {
	var total int64
	for _, doc := range f.docs {
		if doc.StoragePath != nil && *doc.StoragePath == storagePath {
			total++
		}
	}
	return total, nil
}
