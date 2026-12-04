package knowledge

import (
	"context"

	"go.uber.org/zap"

	"github.com/luo303/mindos/backend/internal/platform"
	"github.com/luo303/mindos/backend/internal/task"
)

type documentRepository interface {
	Get(ctx context.Context, ownerID, id int64) (*Document, error)
	GetByContentHash(ctx context.Context, ownerID int64, hash string) (*Document, error)
	List(ctx context.Context, ownerID int64, filter DocumentFilter, limit, offset int) ([]Document, error)
	Count(ctx context.Context, ownerID int64, filter DocumentFilter) (int64, error)
	ListChunks(ctx context.Context, ownerID, documentID int64, limit, offset int) ([]Chunk, error)
	CountChunks(ctx context.Context, ownerID, documentID int64) (int64, error)
	Update(ctx context.Context, ownerID, id int64, patch DocumentPatch) error
	Delete(ctx context.Context, ownerID, id int64) error
	StoragePathRefs(ctx context.Context, storagePath string) (int64, error)

	CreateWithTask(ctx context.Context, doc *Document, kind string) (string, error)
	MarkIndexingWithTask(ctx context.Context, ownerID, documentID int64, kind string) (string, error)
	GetInternal(ctx context.Context, id int64) (*Document, error)
	FinishImport(ctx context.Context, documentID int64, chunks []Chunk, enqueueEmbed bool) error
	MarkFailed(ctx context.Context, documentID int64, code, message string) error
	MarkCancelling(ctx context.Context, documentID int64) error
	MarkReady(ctx context.Context, documentID int64) error

	ListChunkSources(ctx context.Context, documentID int64) ([]ChunkSource, error)
	SaveEmbeddings(ctx context.Context, documentID int64, model string, dimensions int, vectors []ChunkVector) error
	MarkEmbedRunning(ctx context.Context, documentID int64) error
	MarkEmbedFailed(ctx context.Context, documentID int64, code, message string) error
	MarkEmbedPendingWithTask(ctx context.Context, ownerID, documentID int64, kind string) (string, error)
	ListEmbedCandidates(ctx context.Context, ownerID int64, model string, limit int) ([]int64, error)
	CountEmbedCandidates(ctx context.Context, ownerID int64, model string) (int64, error)
}

type taskStore interface {
	ListActive(ctx context.Context, targetType string, targetID int64) ([]task.Task, error)
	CancelPending(ctx context.Context, id int64) (bool, error)
}

type fileStore interface {
	Save(ctx context.Context, data []byte) (platform.SavedFile, error)
	Read(ctx context.Context, relPath string) ([]byte, error)
	Remove(ctx context.Context, relPath string) error
}

// Service 管理文档，并编排导入、重索引和向量化任务。
type Service struct {
	repo           documentRepository
	tasks          taskStore
	store          fileStore
	embedder       Embedder
	maxUploadBytes int64
	log            *zap.Logger
}

// NewService 组装业务层。上传上限为非正数时使用 10 MiB，embedder 为 nil 时跳过向量化。
func NewService(repo documentRepository, store fileStore, tasks taskStore, embedder Embedder, maxUploadBytes int64, log *zap.Logger) *Service {
	if maxUploadBytes <= 0 {
		maxUploadBytes = 10 << 20
	}
	if log == nil {
		log = zap.NewNop()
	}
	return &Service{
		repo:           repo,
		store:          store,
		tasks:          tasks,
		embedder:       embedder,
		maxUploadBytes: maxUploadBytes,
		log:            log,
	}
}
