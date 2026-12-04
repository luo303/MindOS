package knowledge

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestReindexEndpoint(t *testing.T) {
	e, repo, svc := newTestEngine(t, 1<<20)
	if rec, _ := doJSON(t, e, http.MethodPost, "/api/v1/documents/note",
		map[string]string{"content": "# 标题\n\n第一段。\n\n## 小节\n\n第二段。\n"}); rec.Code != http.StatusAccepted {
		t.Fatalf("create status = %d", rec.Code)
	}
	// 先让文档处理完，否则重索引会撞"同文档只能有一个未完成任务"。
	processPending(t, svc, repo)

	// 重索引也是异步的：202 + message_id，文档先置 indexing。
	rec, env := doJSON(t, e, http.MethodPost, "/api/v1/documents/1/reindex", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202, body = %s", rec.Code, rec.Body.String())
	}
	var accepted acceptedDocumentView
	if err := json.Unmarshal(env.Data, &accepted); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if accepted.MessageID == "" {
		t.Error("reindex must return a message id")
	}
	if accepted.Status != StatusIndexing {
		t.Errorf("status = %s, want indexing while the job is queued", accepted.Status)
	}

	processPending(t, svc, repo)
	rec, env = doJSON(t, e, http.MethodGet, "/api/v1/documents/1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d", rec.Code)
	}
	var doc documentView
	if err := json.Unmarshal(env.Data, &doc); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if doc.Status != StatusReady {
		t.Errorf("status = %s, want ready after reindex", doc.Status)
	}
	if doc.ChunkCount != len(repo.chunks[1]) || doc.ChunkCount == 0 {
		t.Errorf("chunk_count = %d, stored = %d", doc.ChunkCount, len(repo.chunks[1]))
	}

	// 同一文档再点一次：已经有一条在跑，返回 409 而不是排两条队。
	// 先重新排一条未执行的任务来模拟"正在跑"。
	if rec, _ := doJSON(t, e, http.MethodPost, "/api/v1/documents/1/reindex", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("second reindex status = %d, want 202", rec.Code)
	}
	rec, env = doJSON(t, e, http.MethodPost, "/api/v1/documents/1/reindex", nil)
	if rec.Code != http.StatusConflict || env.Code != "CONFLICT" {
		t.Fatalf("duplicate reindex: status = %d code = %q, want 409 CONFLICT", rec.Code, env.Code)
	}
}

// 取消进行中的导入：200 + 文档变 failed(cancelled)；再取消一次是 409。
func TestCancelEndpoint(t *testing.T) {
	e, _, _ := newTestEngine(t, 1<<20)

	rec, env := doJSON(t, e, http.MethodPost, "/api/v1/documents/note",
		map[string]string{"content": "# 待取消\n\n正文。\n"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create status = %d", rec.Code)
	}
	var created documentView
	if err := json.Unmarshal(env.Data, &created); err != nil {
		t.Fatalf("decode: %v", err)
	}

	rec, env = doJSON(t, e, http.MethodPost, "/api/v1/documents/1/cancel", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var cancelled documentView
	if err := json.Unmarshal(env.Data, &cancelled); err != nil {
		t.Fatalf("decode cancelled: %v", err)
	}
	if cancelled.Status != StatusFailed || cancelled.ErrorCode != "cancelled" {
		t.Errorf("status = %s error_code = %s, want failed/cancelled", cancelled.Status, cancelled.ErrorCode)
	}

	// 已经没有进行中的任务：409 而不是 404——文档还在，只是没得取消。
	rec, env = doJSON(t, e, http.MethodPost, "/api/v1/documents/1/cancel", nil)
	if rec.Code != http.StatusConflict || env.Code != "CONFLICT" {
		t.Fatalf("second cancel: status = %d code = %q, want 409 CONFLICT", rec.Code, env.Code)
	}
}
