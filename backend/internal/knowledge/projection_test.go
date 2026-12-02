package knowledge

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/elastic/go-elasticsearch/v8"
)

func TestProjectionBulkKeepsDeletedSlotsVersioned(t *testing.T) {
	work := projectionWork{DocumentID: 42, OwnerID: 3, DesiredVersion: 7, Slots: 2}
	body, err := projectionBulk("test-index", work, Document{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected two tombstones, got %d lines", len(lines))
	}
	for offset, id := range []string{"42:0", "42:1"} {
		var action struct{ Index map[string]any }
		var source map[string]any
		if err := json.Unmarshal([]byte(lines[offset*2]), &action); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(lines[offset*2+1]), &source); err != nil {
			t.Fatal(err)
		}
		if action.Index["_id"] != id || action.Index["version"] != float64(7) || action.Index["version_type"] != "external_gte" || source["status"] != "deleted" || source["content"] != nil {
			t.Fatalf("unexpected projection: %v %+v", action, source)
		}
	}
}

type projectionRoundTripper func(*http.Request) (*http.Response, error)

func (transport projectionRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestProjectionReconcilesWithoutQueueAfterPartialFailureIntegration(t *testing.T) {
	database, owner := setupKnowledgeDB(t)
	repo := NewRepository(database)
	doc := newIntegrationDocument(owner, "测试补偿")
	if err := repo.CreateWithChunks(t.Context(), doc, chunkFixture(2)); err != nil {
		t.Fatal(err)
	}
	partialFailure := true
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{"http://projection.test"},
		Transport: projectionRoundTripper(func(request *http.Request) (*http.Response, error) {
			response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"X-Elastic-Product": {"Elasticsearch"}}}
			if strings.HasSuffix(request.URL.Path, "/_refresh") {
				response.Body = io.NopCloser(strings.NewReader(`{"_shards":{"total":1,"successful":1,"failed":0}}`))
				return response, nil
			}
			lines := bufio.NewScanner(request.Body)
			items := make([]map[string]any, 0, 2)
			for lines.Scan() {
				var row struct {
					Index struct {
						ID      string `json:"_id"`
						Version int64  `json:"version"`
					}
				}
				if err := json.Unmarshal(lines.Bytes(), &row); err != nil {
					return nil, err
				}
				lines.Scan()
				status := http.StatusCreated
				if partialFailure && len(items) == 1 {
					status = http.StatusBadRequest
				}
				items = append(items, map[string]any{"index": map[string]any{
					"status": status, "_id": row.Index.ID, "_version": row.Index.Version,
				}})
			}
			data, err := json.Marshal(map[string]any{"items": items})
			response.Body = io.NopCloser(strings.NewReader(string(data)))
			return response, err
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	indexer := NewSearchIndexer(database, client, "fixture", nil)
	check := func(want string) {
		t.Helper()
		states, err := repo.ReadProjectionStatus(t.Context(), doc.ID)
		if err != nil || len(states) != 1 || states[0].Status != want {
			t.Fatalf("projection state %v (error %v), want %s", states, err, want)
		}
	}
	check("pending")
	if count, err := indexer.ReconcileDue(t.Context(), 10); err != nil || count != 1 {
		t.Fatalf("initial reconcile: count=%d err=%v", count, err)
	}
	check("pending")
	if count, err := indexer.ReconcileDue(t.Context(), 10); err != nil || count != 0 {
		t.Fatalf("expected retry backoff, count=%d err=%v", count, err)
	}
	partialFailure = false
	if err := database.Exec(`UPDATE document_search_sync SET available_at=now() WHERE document_id=?`, doc.ID).Error; err != nil {
		t.Fatal(err)
	}
	if count, err := indexer.ReconcileDue(t.Context(), 10); err != nil || count != 1 {
		t.Fatalf("retry reconcile: count=%d err=%v", count, err)
	}
	check("synced")
}

func TestProjectionCannotIgnoreFailedOrMissingBulkItems(t *testing.T) {
	for _, response := range []string{
		`{"errors":true,"items":[{"index":{"status":201,"_id":"42:0","_version":7}},{"index":{"status":400}}]}`,
		`{"errors":false,"items":[{"index":{"status":201,"_id":"42:0","_version":7}}]}`,
		`{"errors":false,"items":[{"index":{"status":201,"_id":"42:0","_version":7}},{"index":{"status":201,"_id":"42:1","_version":6}}]}`,
	} {
		if err := verifyProjectionBulk(response, projectionWork{DocumentID: 42, DesiredVersion: 7, Slots: 2}); err == nil {
			t.Fatalf("unchecked response %s", response)
		}
	}
}
