package knowledge

import (
	"time"
)

// documentView 定义文档的公开 JSON 字段。
type documentView struct {
	ID           int64         `json:"id"`
	Title        string        `json:"title"`
	SourceType   string        `json:"source_type"`
	MIME         string        `json:"mime"`
	SizeBytes    int64         `json:"size_bytes"`
	ContentHash  string        `json:"content_hash"`
	Collection   string        `json:"collection"`
	Tags         []string      `json:"tags"`
	Status       string        `json:"status"`
	ChunkCount   int           `json:"chunk_count"`
	ErrorCode    string        `json:"error_code,omitempty"`
	ErrorMessage string        `json:"error_message,omitempty"`
	Embedding    embeddingView `json:"embedding"`
	CreatedAt    time.Time     `json:"created_at"`
	UpdatedAt    time.Time     `json:"updated_at"`
}

type embeddingView struct {
	Status       string     `json:"status"`
	Model        string     `json:"model"`
	Dimensions   int        `json:"dimensions"`
	Chunks       int        `json:"chunks"`
	EmbeddedAt   *time.Time `json:"embedded_at"`
	ErrorCode    string     `json:"error_code,omitempty"`
	ErrorMessage string     `json:"error_message,omitempty"`
}

// acceptedDocumentView 包含受理时的文档快照与 outbox 消息编号。
type acceptedDocumentView struct {
	documentView
	MessageID string `json:"message_id"`
}

type chunkView struct {
	ID          int64  `json:"id"`
	Seq         int    `json:"seq"`
	Content     string `json:"content"`
	Heading     string `json:"heading,omitempty"`
	StartOffset int    `json:"start_offset"`
	EndOffset   int    `json:"end_offset"`
	TokenCount  int    `json:"token_count"`
}

func newDocumentView(doc *Document) documentView {
	tags := []string(doc.Tags)
	if tags == nil {
		// 空标签序列化为 []。
		tags = []string{}
	}
	view := documentView{
		ID:          doc.ID,
		Title:       doc.Title,
		SourceType:  doc.SourceType,
		MIME:        doc.MIME,
		SizeBytes:   doc.SizeBytes,
		ContentHash: doc.ContentHash,
		Tags:        tags,
		Status:      doc.Status,
		ChunkCount:  doc.ChunkCount,
		Embedding:   newEmbeddingView(doc),
		CreatedAt:   doc.CreatedAt,
		UpdatedAt:   doc.UpdatedAt,
	}
	if doc.Collection != nil {
		view.Collection = *doc.Collection
	}
	if doc.ErrorCode != nil {
		view.ErrorCode = *doc.ErrorCode
	}
	if doc.ErrorMessage != nil {
		view.ErrorMessage = *doc.ErrorMessage
	}
	return view
}

func newEmbeddingView(doc *Document) embeddingView {
	view := embeddingView{
		Status:     doc.EmbedStatus,
		Chunks:     doc.EmbeddedChunks,
		EmbeddedAt: doc.EmbeddedAt,
	}
	if doc.EmbedModel != nil {
		view.Model = *doc.EmbedModel
	}
	if doc.EmbedDimensions != nil {
		view.Dimensions = *doc.EmbedDimensions
	}
	if doc.EmbedErrorCode != nil {
		view.ErrorCode = *doc.EmbedErrorCode
	}
	if doc.EmbedErrorMessage != nil {
		view.ErrorMessage = *doc.EmbedErrorMessage
	}
	return view
}

func newChunkView(c *Chunk) chunkView {
	view := chunkView{
		ID:          c.ID,
		Seq:         c.Seq,
		Content:     c.Content,
		StartOffset: c.StartOffset,
		EndOffset:   c.EndOffset,
		TokenCount:  c.TokenCount,
	}
	if c.Heading != nil {
		view.Heading = *c.Heading
	}
	return view
}
