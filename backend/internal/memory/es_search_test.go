package memory

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestMemoryESQueriesFilterBeforeCandidateSelection(t *testing.T) {
	for _, semantic := range []bool{false, true} {
		t.Run(fmt.Sprint(semantic), func(t *testing.T) {
			index := testMemoryIndex(t, func(req *http.Request) (*http.Response, error) {
				var body struct {
					Size   int      `json:"size"`
					Source []string `json:"_source"`
					Query  struct {
						Bool struct{ Filter []map[string]any }
					}
					KNN struct {
						Filter     []map[string]any
						Similarity float64
					}
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					return nil, err
				}
				filters := body.Query.Bool.Filter
				if semantic {
					filters = body.KNN.Filter
				}
				seen := make(map[string]string)
				for _, filter := range filters {
					if term, ok := filter["term"].(map[string]any); ok {
						for key, value := range term {
							seen[key] = fmt.Sprint(value)
						}
					}
				}
				if req.URL.Path != "/test-memories/_search" || body.Size != 24 || fmt.Sprint(body.Source) != "[memory_id version]" || seen["owner_id"] != "9" || seen["status"] != "active" || len(filters) < 3 || filters[2]["bool"] == nil || (semantic && (seen["model_key"] != "m" || body.KNN.Similarity != 0.45)) {
					t.Errorf("invalid query: %+v, filters %+v", body, filters)
				}
				return memoryESResponse(200, `{"hits":{"hits":[{"_source":{"memory_id":3,"version":2}}]}}`), nil
			})
			var vector []float32
			if semantic {
				vector = make([]float32, 1024)
				vector[0] = 1
			}
			rows, err := index.search(t.Context(), 9, "项目", "m", vector, 24)
			if err != nil || len(rows) != 1 || rows[0].ID != 3 || rows[0].Version != 2 {
				t.Fatalf("candidates = %+v, %v", rows, err)
			}
		})
	}
}

func TestMemoryESDoesNotUsePartialResults(t *testing.T) {
	index := testMemoryIndex(t, func(*http.Request) (*http.Response, error) {
		return memoryESResponse(200, `{"_shards":{"failed":1},"hits":{"hits":[{"_source":{"memory_id":3,"version":2}}]}}`), nil
	})
	if rows, err := index.search(t.Context(), 9, "项目", "", nil, 24); err == nil || len(rows) != 0 {
		t.Fatalf("partial hits treated as complete: %+v, %v", rows, err)
	}
}

func TestMemoryESNeverFallsBackToPGAndExpandsOnlyAfterRejectionIntegration(t *testing.T) {
	service, db, owner, other := setupMemory(t)
	ctx := t.Context()
	var conversation int64
	if err := db.Raw("INSERT INTO conversations(owner_id) VALUES (?) RETURNING id", owner).Scan(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	item, err := service.CreateEntry(ctx, owner, "关键词青墨木柜", Metadata{Category: "project"})
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := service.CreateEntry(ctx, other, "关键词青墨木柜", Metadata{Category: "project"})
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"empty", "failed", "expand", "semantic_only", "both_failed", "words_only", "disabled_during_query"} {
		t.Run(mode, func(t *testing.T) {
			calls := make(chan int, 4)
			service.WithEmbeddings(nil, "fixed", "fixed")
			if mode == "semantic_only" || mode == "both_failed" || mode == "words_only" {
				service.WithEmbeddings(searchTestEmbedder{}, "fixed", "fixed")
			}
			service.WithESRecall(testMemoryIndex(t, func(req *http.Request) (*http.Response, error) {
				var body struct {
					Size int
					KNN  json.RawMessage
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					return nil, err
				}
				select {
				case calls <- body.Size:
				default:
					return nil, fmt.Errorf("unexpected repeated search")
				}
				if mode == "failed" || mode == "both_failed" || (mode == "semantic_only" && body.KNN == nil) || (mode == "words_only" && body.KNN != nil) {
					return memoryESResponse(503, `{"error":"test"}`), nil
				}
				if mode == "disabled_during_query" {
					off := true
					if _, err := service.SetSettings(req.Context(), owner, conversation, "", &off); err != nil {
						t.Errorf("turn memory off during ES query: %v", err)
						return nil, err
					}
				}
				var hits []string
				if mode == "expand" || mode == "semantic_only" {
					hits = append(hits, fmt.Sprintf(`{"_source":{"memory_id":%d,"version":1}}`, foreign.ID))
				}
				if mode == "expand" && body.Size == 24 {
					for offset := range 23 {
						hits = append(hits, fmt.Sprintf(`{"_source":{"memory_id":%d,"version":1}}`, 1000+offset))
					}
				} else if mode == "expand" || mode == "semantic_only" || mode == "words_only" || mode == "disabled_during_query" {
					hits = append(hits, fmt.Sprintf(`{"_source":{"memory_id":%d,"version":1,"value":"wrong"}}`, item.ID))
				}
				return memoryESResponse(200, `{"hits":{"hits":[`+strings.Join(hits, ",")+`]}}`), nil
			}), nil)
			hits, err := service.SearchMemories(t.Context(), owner, conversation, "关键词青墨木柜", 1)
			close(calls)
			var widths []int
			for width := range calls {
				widths = append(widths, width)
			}
			switch mode {
			case "failed", "empty", "both_failed", "disabled_during_query":
				expectedCalls := 1
				if mode == "both_failed" {
					expectedCalls = 2
				}
				if (err != nil) != (mode == "failed" || mode == "both_failed") || len(hits) != 0 || len(widths) != expectedCalls {
					t.Fatalf("ES %s did not terminate without PG recall: %+v, %v (%v)", mode, hits, err, widths)
				}
			case "expand", "semantic_only", "words_only":
				if err != nil || len(hits) != 1 || hits[0].ID != item.ID || hits[0].Text != item.Value || len(widths) != 2 || (mode == "expand" && widths[1] != 48) {
					t.Fatalf("bad authorized recall: %+v, %v (%v)", hits, err, widths)
				}
			}
		})
	}
}
