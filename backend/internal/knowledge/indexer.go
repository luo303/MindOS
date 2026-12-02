package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/elastic/go-elasticsearch/v8"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// SearchIndexer 把 PG 的文档分块投影到 ES。Outbox 和补扫唤醒同一个持久任务。
type SearchIndexer struct {
	db          *gorm.DB
	client      *elasticsearch.Client
	chunksIndex string
	log         *zap.Logger
}

// NewSearchIndexer 组装索引器。indexPrefix 为空时用 mindos。
func NewSearchIndexer(db *gorm.DB, client *elasticsearch.Client, indexPrefix string, log *zap.Logger) *SearchIndexer {
	if log == nil {
		log = zap.NewNop()
	}
	return &SearchIndexer{db: db, client: client, chunksIndex: chunksProjectionAlias(indexPrefix), log: log}
}

type indexChunk struct {
	ID            int64
	Seq           int
	Content       string
	Heading       *string
	StartOffset   int
	EndOffset     int
	EmbedModel    *string
	EmbeddingText *string
}

// UpsertDocument 对账当前期望版本。内部消息只提供唤醒，不包含要写入的内容。
func (indexer *SearchIndexer) UpsertDocument(ctx context.Context, documentID int64) error {
	workCtx, cancel := context.WithTimeout(ctx, projectionTimeout)
	defer cancel()
	work, err := indexer.claimProjection(workCtx, documentID)
	if err != nil || work.DocumentID == 0 {
		return err
	}
	doc, chunks, current, err := indexer.snapshotProjection(workCtx, work)
	if err != nil {
		return indexer.finishProjection(ctx, work, fmt.Errorf("read projection snapshot failed"))
	}
	if !current {
		return nil
	}
	const batchSize = 100
	for start := 0; start < work.Slots; start += batchSize {
		batch := work
		batch.FirstSlot = start
		batch.Slots = min(start+batchSize, work.Slots)
		body, err := projectionBulk(indexer.chunksIndex, batch, doc, chunks)
		if err == nil {
			var response []byte
			response, err = indexer.bulk(workCtx, body)
			if err == nil {
				err = verifyProjectionBulk(string(response), batch)
			}
		}
		if err != nil {
			return indexer.finishProjection(ctx, work, err)
		}
	}
	if work.Slots > 0 {
		if err := indexer.refreshProjection(workCtx); err != nil {
			return indexer.finishProjection(ctx, work, err)
		}
	}
	return indexer.finishProjection(ctx, work, nil)
}

// DeleteDocument 唤醒删除投影；已移除的槽位保留不含内容的版本墓碑。
func (indexer *SearchIndexer) DeleteDocument(ctx context.Context, documentID int64) error {
	return indexer.UpsertDocument(ctx, documentID)
}

func projectionBulk(index string, work projectionWork, doc Document, chunks []indexChunk) ([]byte, error) {
	bySlot := make(map[int]indexChunk)
	for _, chunk := range chunks {
		if chunk.Seq >= work.FirstSlot && chunk.Seq < work.Slots {
			bySlot[chunk.Seq] = chunk
		}
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	for slot := work.FirstSlot; slot < work.Slots; slot++ {
		meta := map[string]any{"index": map[string]any{
			"_index": index, "_id": projectionSlotID(work.DocumentID, slot),
			"version": work.DesiredVersion, "version_type": "external_gte",
		}}
		if err := encoder.Encode(meta); err != nil {
			return nil, fmt.Errorf("encode bulk metadata: %w", err)
		}
		source := map[string]any{
			"document_id": work.DocumentID, "owner_id": work.OwnerID, "seq": slot, "status": "deleted",
		}
		if chunk, exists := bySlot[slot]; exists {
			source["chunk_id"], source["status"] = chunk.ID, StatusReady
			source["title"], source["content"], source["heading"] = doc.Title, chunk.Content, derefString(chunk.Heading)
			source["collection"], source["tags"] = derefString(doc.Collection), []string(doc.Tags)
			source["start_offset"], source["end_offset"] = chunk.StartOffset, chunk.EndOffset
			if chunk.EmbedModel != nil {
				source["embed_model"] = *chunk.EmbedModel
			}
			if chunk.EmbeddingText != nil {
				var vector []float32
				if err := json.Unmarshal([]byte(*chunk.EmbeddingText), &vector); err != nil || len(vector) != EmbeddingDimensions {
					return nil, fmt.Errorf("invalid stored embedding for chunk %d", chunk.ID)
				}
				source["embedding"] = vector
			}
		}
		if err := encoder.Encode(source); err != nil {
			return nil, fmt.Errorf("encode bulk source for slot %d", slot)
		}
	}
	return buf.Bytes(), nil
}

func verifyProjectionBulk(body string, work projectionWork) error {
	var parsed struct {
		Items []struct {
			Index struct {
				Status  int
				ID      string `json:"_id"`
				Version int64  `json:"_version"`
			}
		}
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		return fmt.Errorf("decode bulk response: %w", err)
	}
	if len(parsed.Items) != work.Slots-work.FirstSlot {
		return fmt.Errorf("unverified bulk item count for document %d", work.DocumentID)
	}
	for offset, item := range parsed.Items {
		slot := offset + work.FirstSlot
		if (item.Index.Status != 200 && item.Index.Status != 201) || item.Index.ID != projectionSlotID(work.DocumentID, slot) || item.Index.Version != work.DesiredVersion {
			return fmt.Errorf("bulk projection document %d slot %d not confirmed: status %d", work.DocumentID, slot, item.Index.Status)
		}
	}
	return nil
}

func projectionSlotID(documentID int64, slot int) string {
	return strconv.FormatInt(documentID, 10) + ":" + strconv.Itoa(slot)
}

func (indexer *SearchIndexer) bulk(ctx context.Context, body []byte) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "/_bulk?require_alias=true", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-ndjson")
	response, err := indexer.client.Perform(request)
	if err != nil {
		return nil, fmt.Errorf("bulk projection request failed")
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		return nil, fmt.Errorf("bulk projection request: status %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return nil, fmt.Errorf("read bulk projection response failed")
	}
	return data, nil
}

func (indexer *SearchIndexer) refreshProjection(ctx context.Context) error {
	response, err := esRequest(ctx, indexer.client, http.MethodPost, "/"+indexer.chunksIndex+"/_refresh", "")
	if err != nil || response.status != http.StatusOK {
		return fmt.Errorf("refresh knowledge projection failed")
	}
	var result struct {
		Shards *struct {
			Total      int
			Successful int
			Failed     int
		} `json:"_shards"`
	}
	if err := json.Unmarshal([]byte(response.body), &result); err != nil || result.Shards == nil ||
		result.Shards.Total == 0 || result.Shards.Failed != 0 || result.Shards.Successful != result.Shards.Total {
		return fmt.Errorf("refresh knowledge projection shards not verified")
	}
	return nil
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
