package knowledge

import "errors"

var (
	// ErrEmptyDocument 表示正文去掉空白后为空——空文档没有可切分的内容。
	ErrEmptyDocument = errors.New("document is empty")
	// ErrNotUTF8 表示内容不是合法 UTF-8（例如误传了 PDF 或压缩包）。
	ErrNotUTF8 = errors.New("document is not valid UTF-8 text")
	// ErrTooLarge 表示超过 STORAGE_MAX_UPLOAD_BYTES。
	ErrTooLarge = errors.New("document exceeds the upload size limit")
	// ErrDuplicate 表示同内容的文档已存在（content_hash 唯一索引冲突）。
	ErrDuplicate = errors.New("document content already exists")
	// ErrNotFound 表示文档不存在。
	ErrNotFound = errors.New("document not found")
	// ErrSourceMissing 表示原文已丢失，重试无法恢复。
	ErrSourceMissing = errors.New("document source is missing")
	// ErrInvalidMetadata 表示分类或标签不合法（超长、含分隔符、数量过多）。
	ErrInvalidMetadata = errors.New("invalid document metadata")
	// ErrStorageUnavailable 表示可重试的对象存储读取失败。
	ErrStorageUnavailable = errors.New("document storage is unavailable")
	// ErrNoProcessing 表示该文档当前没有进行中的处理可以取消。
	ErrNoProcessing = errors.New("no processing in progress")
	// ErrReindexRunning 表示同一文档已有未完成的重索引任务。
	ErrReindexRunning = errors.New("document reindex is already running")
	// ErrEmbedRunning 表示同一文档已有未完成的向量化任务。
	ErrEmbedRunning = errors.New("embedding for this document is already running")
	// ErrNotReady 表示文档还没处理完（pending/indexing），现在没有分块可向量化。
	ErrNotReady = errors.New("document is not ready for embedding")
	// ErrNoChunks 表示文档已就绪但没有任何分块——没有可向量化的内容。
	ErrNoChunks = errors.New("document has no chunks to embed")

	// ErrEmbeddingNotConfigured 表示未配置向量模型，导入时会跳过向量化。
	ErrEmbeddingNotConfigured = errors.New("embedding model is not configured")
	// ErrEmbeddingAuth 表示凭据被拒（401/403）：Key 错或过期。
	ErrEmbeddingAuth = errors.New("embedding provider rejected the credentials")
	// ErrEmbeddingBadRequest 表示请求被拒（模型名错、单条输入过长等）。
	ErrEmbeddingBadRequest = errors.New("embedding provider rejected the input")
	// ErrEmbeddingDimensionMismatch 表示返回维度与 vector(1024) 不符。
	ErrEmbeddingDimensionMismatch = errors.New("embedding dimension mismatch")
	// ErrEmbeddingUnavailable 表示限流、超时或其他可重试的向量服务失败。
	ErrEmbeddingUnavailable = errors.New("embedding provider is unavailable")
	// ErrStaleChunks 表示这次向量化读到的分块已被重索引整体替换，结果作废。
	// worker 将过时结果记入任务历史，保留现有文档状态。
	ErrStaleChunks = errors.New("chunk set was replaced, embedding result discarded")
)

// 向量化错误码同时用于文档和任务记录。
const (
	// EmbedNotConfiguredCode 表示"没配模型所以没做"，是合法状态而非故障。
	EmbedNotConfiguredCode = "not_configured"
	EmbedAuthCode          = "embedding_auth_failed"
	EmbedBadRequestCode    = "embedding_bad_request"
	EmbedDimensionCode     = "embedding_dimension_mismatch"
	EmbedUnavailableCode   = "embedding_unavailable"
	NoChunksCode           = "no_chunks"
	// EmbedStaleCode 只写入任务历史。
	EmbedStaleCode = "stale_chunks"
)

// IsPermanent 报告 worker 是否应结束重试。
// 消费端单独处理 ErrStaleChunks，记录已作废的结果。
func IsPermanent(err error) bool {
	switch {
	case errors.Is(err, ErrUnsupportedType),
		errors.Is(err, ErrEmptyDocument),
		errors.Is(err, ErrNotUTF8),
		errors.Is(err, ErrInvalidMetadata),
		errors.Is(err, ErrSourceMissing),
		errors.Is(err, ErrNotFound),
		errors.Is(err, ErrEmbeddingNotConfigured),
		errors.Is(err, ErrEmbeddingAuth),
		errors.Is(err, ErrEmbeddingBadRequest),
		errors.Is(err, ErrEmbeddingDimensionMismatch),
		errors.Is(err, ErrNoChunks):
		return true
	default:
		return false
	}
}

// ErrorCode 返回文档和任务共用的稳定错误码。
func ErrorCode(err error) string {
	switch {
	case errors.Is(err, ErrUnsupportedType):
		return "unsupported_type"
	case errors.Is(err, ErrEmptyDocument):
		return "empty_document"
	case errors.Is(err, ErrNotUTF8):
		return "not_utf8"
	case errors.Is(err, ErrInvalidMetadata):
		return "invalid_metadata"
	case errors.Is(err, ErrSourceMissing):
		return "source_missing"
	case errors.Is(err, ErrStorageUnavailable):
		return "storage_unavailable"
	case errors.Is(err, ErrEmbeddingNotConfigured):
		return EmbedNotConfiguredCode
	case errors.Is(err, ErrEmbeddingAuth):
		return EmbedAuthCode
	case errors.Is(err, ErrEmbeddingBadRequest):
		return EmbedBadRequestCode
	case errors.Is(err, ErrEmbeddingDimensionMismatch):
		return EmbedDimensionCode
	case errors.Is(err, ErrEmbeddingUnavailable):
		return EmbedUnavailableCode
	case errors.Is(err, ErrNoChunks):
		return NoChunksCode
	case errors.Is(err, ErrStaleChunks):
		return EmbedStaleCode
	case errors.Is(err, ErrNotFound):
		return "document_not_found"
	default:
		return "process_failed"
	}
}
