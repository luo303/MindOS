package memory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/luo303/mindos/backend/internal/platform"
	"github.com/pgvector/pgvector-go"
)

// Index is the Elasticsearch read model for long-term memory only.
type Index struct {
	client *elasticsearch.Client
	alias  string
}

// NewIndex binds memory projection operations to the configured alias.
func NewIndex(client *elasticsearch.Client, prefix string) *Index {
	return &Index{client: client, alias: prefix + "-memories"}
}

var memoryIndexMapping = json.RawMessage(`{
  "settings":{"refresh_interval":"1s"},
  "mappings":{"dynamic":"strict","properties":{
    "owner_id":{"type":"long"}, "memory_id":{"type":"long"}, "version":{"type":"integer"},
    "status":{"type":"keyword"}, "expires_at":{"type":"date"},
    "value":{"type":"text","analyzer":"smartcn"}, "scope":{"type":"text","analyzer":"smartcn"},
    "model_key":{"type":"keyword"}, "embedding":{"type":"dense_vector","dims":1024,"index":true,"similarity":"cosine"}
  }}
}`)

// Ensure creates the first index and alias if the alias does not already exist.
func (index *Index) Ensure(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	aliasPath := "/_alias/" + index.alias
	status, err := index.request(ctx, http.MethodHead, aliasPath, nil, nil)
	if err != nil || status == http.StatusOK {
		return err
	}
	if status != http.StatusNotFound {
		return fmt.Errorf("check memory index alias: status %d", status)
	}
	physical := index.alias + "-v1"
	status, err = index.request(ctx, http.MethodHead, "/"+physical, nil, nil)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		var result struct{ Error struct{ Type string } }
		status, err = index.request(ctx, http.MethodPut, "/"+physical, memoryIndexMapping, &result)
		if err != nil {
			return err
		}
		if status >= 300 && result.Error.Type != "resource_already_exists_exception" {
			return fmt.Errorf("create memory index: status %d", status)
		}
	} else if status != http.StatusOK {
		return fmt.Errorf("check memory index: status %d", status)
	}
	status, err = index.request(ctx, http.MethodPut, "/"+physical+aliasPath, nil, nil)
	if err != nil {
		return err
	}
	if status >= 300 {
		return fmt.Errorf("attach memory index alias: status %d", status)
	}
	return nil
}

type memoryProjection struct {
	OwnerID   int64      `json:"owner_id"`
	MemoryID  int64      `json:"memory_id"`
	Version   int        `json:"version"`
	Status    string     `json:"status"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Value     string     `json:"value,omitempty"`
	Scope     string     `json:"scope,omitempty"`
	ModelKey  string     `json:"model_key,omitempty"`
	Embedding []float32  `json:"embedding,omitempty"`
}

func projectMemory(item Memory, modelKey string, vector []float32) memoryProjection {
	doc := memoryProjection{OwnerID: item.OwnerID, MemoryID: item.ID, Version: item.Version, Status: item.Status}
	if item.Status == active {
		doc.ExpiresAt, doc.Value, doc.Scope = item.ExpiresAt, item.Value, item.Scope
		if validMemoryVector(vector) {
			doc.ModelKey, doc.Embedding = modelKey, vector
		}
	}
	return doc
}

const updateMemoryProjection = `
def incoming = params.doc;
if (ctx.op == 'create' || incoming.version > ctx._source.version) {
  ctx._source = incoming;
} else if (incoming.version == ctx._source.version && incoming.status == 'active' && ctx._source.status == 'active'
           && incoming.containsKey('embedding') && (!ctx._source.containsKey('embedding') || ctx._source.model_key != incoming.model_key)) {
  ctx._source.model_key = incoming.model_key;
  ctx._source.embedding = incoming.embedding;
} else {
  ctx.op = 'noop';
}`

func (index *Index) upsert(ctx context.Context, doc memoryProjection) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	path := fmt.Sprintf("/%s/_update/%d:%d?require_alias=true&refresh=wait_for&retry_on_conflict=2", index.alias, doc.OwnerID, doc.MemoryID)
	status, err := index.request(ctx, http.MethodPost, path, map[string]any{
		"scripted_upsert": true, "upsert": map[string]any{},
		"script": map[string]any{"lang": "painless", "source": updateMemoryProjection, "params": map[string]any{"doc": doc}},
	}, nil)
	if err != nil {
		return err
	}
	if status >= 300 {
		return fmt.Errorf("write memory index: status %d", status)
	}
	return nil
}

func (index *Index) request(ctx context.Context, method, path string, input, output any) (int, error) {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return 0, fmt.Errorf("encode memory index request")
		}
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, path, body)
	if err != nil {
		return 0, fmt.Errorf("build memory index request")
	}
	if input != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := index.client.Perform(request)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, fmt.Errorf("memory index transport failed")
	}
	defer response.Body.Close()
	const bodyLimit = 1 << 20
	if output != nil && (response.StatusCode < 300 || method == http.MethodPut) {
		if err := json.NewDecoder(io.LimitReader(response.Body, bodyLimit)).Decode(output); err != nil {
			return response.StatusCode, fmt.Errorf("decode memory index response: status %d", response.StatusCode)
		}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, bodyLimit))
	return response.StatusCode, nil
}

type projectionRow struct {
	Memory
	VectorText string
}

const projectionSelect = `SELECT m.id, m.owner_id, m.version, m.status, m.value, m.scope, m.expires_at,
	coalesce(v.embedding::text, '') AS vector_text FROM memories m
	LEFT JOIN memory_vectors v ON m.status = 'active' AND v.owner_id = m.owner_id AND v.memory_id = m.id
	AND v.version = m.version AND v.model_key = ?`

func (row projectionRow) document(modelKey string) (memoryProjection, error) {
	var vector pgvector.Vector
	if row.VectorText != "" {
		if err := vector.Scan(row.VectorText); err != nil {
			return memoryProjection{}, fmt.Errorf("decode persisted memory vector")
		}
	}
	return projectMemory(row.Memory, modelKey, vector.Slice()), nil
}

// SyncIndex handles a trusted internal outbox message by projecting the latest PG version.
func (service *Service) SyncIndex(ctx context.Context, index *Index, envelope platform.Envelope) error {
	var event struct {
		OwnerID  int64 `json:"owner_id"`
		MemoryID int64 `json:"memory_id"`
		Version  int   `json:"version"`
	}
	if err := json.Unmarshal(envelope.Payload, &event); err != nil || event.OwnerID <= 0 || event.MemoryID <= 0 || event.Version <= 0 {
		return fmt.Errorf("invalid memory index event")
	}
	readCtx, cancel := context.WithTimeout(ctx, time.Second)
	var row projectionRow
	result := service.repo.db.WithContext(readCtx).Raw(projectionSelect+` WHERE m.owner_id = ? AND m.id = ?`, service.modelKey, event.OwnerID, event.MemoryID).Scan(&row)
	cancel()
	if result.Error != nil {
		return fmt.Errorf("read memory projection failed: owner=%d memory=%d version=%d", event.OwnerID, event.MemoryID, event.Version)
	}
	if result.RowsAffected == 0 {
		return nil
	}
	if row.Version < event.Version {
		return fmt.Errorf("memory projection version is behind event: owner=%d memory=%d version=%d", event.OwnerID, event.MemoryID, event.Version)
	}
	doc, err := row.document(service.modelKey)
	if err != nil {
		return err
	}
	if err := index.upsert(ctx, doc); err != nil {
		return fmt.Errorf("sync memory projection owner=%d memory=%d version=%d: %w", doc.OwnerID, doc.MemoryID, doc.Version, err)
	}
	return nil
}
