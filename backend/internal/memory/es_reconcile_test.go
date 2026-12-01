package memory

import (
	"net/http"
	"testing"
)

func TestMemoryReconciliationDistinguishesNewerAndIncompleteProjections(t *testing.T) {
	want := memoryProjection{Version: 2, Status: active, ModelKey: "current", Embedding: []float32{1}}
	for _, test := range []struct {
		name  string
		got   indexState
		state string
	}{
		{"missing", indexState{}, "missing"},
		{"old version", indexState{Found: true, Source: memoryProjection{Version: 1, Status: active}}, "behind"},
		{"old model", indexState{Found: true, Source: memoryProjection{Version: 2, Status: active, ModelKey: "old"}}, "behind"},
		{"current", indexState{Found: true, Source: memoryProjection{Version: 2, Status: active, ModelKey: "current"}}, ""},
		{"ahead", indexState{Found: true, Source: memoryProjection{Version: 3, Status: archived}}, "ahead"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if actual := projectionDifference(test.got, want); actual != test.state {
				t.Fatalf("difference = %q, want %q", actual, test.state)
			}
		})
	}
}

func TestMemoryReconciliationDoesNotCountUnrefreshedWriteAsRepaired(t *testing.T) {
	index := testMemoryIndex(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/test-memories/_mget" {
			if req.URL.Query().Get("realtime") != "false" {
				return memoryESResponse(200, `{"docs":[{"_id":"7:9","found":true,"_source":{"version":2,"status":"active"}}]}`), nil
			}
			return memoryESResponse(200, `{"docs":[{"_id":"7:9","found":false}]}`), nil
		}
		return memoryESResponse(504, `{"error":"refresh timed out"}`), nil
	})
	var report ReconcileReport
	doc := memoryProjection{OwnerID: 7, MemoryID: 9, Version: 2, Status: active}
	if err := index.reconcilePage(t.Context(), []memoryProjection{doc}, true, &report); err == nil || report.Failed != 1 || report.Repaired != 0 {
		t.Fatalf("reported unrefreshed repair as visible: %+v, %v", report, err)
	}
}
