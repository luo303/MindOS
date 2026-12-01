package memory

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/elastic/go-elasticsearch/v8"
)

type memoryESTransport func(*http.Request) (*http.Response, error)

func (transport memoryESTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func memoryESResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"X-Elastic-Product": {"Elasticsearch"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func testMemoryIndex(t *testing.T, transport memoryESTransport) *Index {
	t.Helper()
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{"http://localhost:9200"}, Transport: transport, DisableRetry: true})
	if err != nil {
		t.Fatal(err)
	}
	return NewIndex(client, "test")
}

func TestMemoryIndexUpdatesOnlyAliasWithVersionedArchiveStub(t *testing.T) {
	index := testMemoryIndex(t, func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || req.URL.Path != "/test-memories/_update/7:9" || req.URL.Query().Get("require_alias") != "true" || req.URL.Query().Get("refresh") != "wait_for" {
			t.Fatalf("unexpected update destination: %s %s", req.Method, req.URL)
		}
		var payload struct {
			ScriptedUpsert bool `json:"scripted_upsert"`
			Script         struct{ Params struct{ Doc map[string]any } }
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		doc := payload.Script.Params.Doc
		if !payload.ScriptedUpsert || doc["version"] != float64(2) || doc["status"] != "archived" || doc["value"] != nil || doc["embedding"] != nil {
			t.Fatalf("invalid archive projection: %+v", doc)
		}
		return memoryESResponse(200, `{ "result": "updated" }`), nil
	})
	if err := index.upsert(t.Context(), projectMemory(Memory{ID: 9, OwnerID: 7, Version: 2, Status: archived, Value: "must not persist"}, "model", []float32{1})); err != nil {
		t.Fatal(err)
	}
}
