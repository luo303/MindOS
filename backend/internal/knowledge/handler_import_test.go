package knowledge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func doUpload(t *testing.T, e *gin.Engine, filename string, content []byte) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	var env envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("response is not an envelope: %v (%s)", err, rec.Body.String())
	}
	return rec, env
}

// 导入是"受理 + 后台执行"两段：接口返回 202 时文档还是 pending，
// 分块要等 worker 跑完。这个用例把两段的边界钉住，
// 免得以后有人把切分又塞回请求里。
func TestCreateFileEndpoint(t *testing.T) {
	e, repo, svc := newTestEngine(t, 1<<20)

	rec, env := doUpload(t, e, "guide.md", []byte("# 标题\n\n正文内容。\n"))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202, body = %s", rec.Code, rec.Body.String())
	}
	if env.Code != "OK" {
		t.Fatalf("envelope code = %q", env.Code)
	}

	var accepted importedDocumentView
	if err := json.Unmarshal(env.Data, &accepted); err != nil {
		t.Fatalf("decode document: %v", err)
	}
	if accepted.ID == 0 || accepted.Title != "guide" {
		t.Fatalf("unexpected document view: %+v", accepted)
	}
	// 202 的含义：记录与任务已落库，但内容还没处理。
	if accepted.Status != StatusPending {
		t.Errorf("status = %s, want pending in the 202 response", accepted.Status)
	}
	if accepted.ChunkCount != 0 {
		t.Errorf("chunk_count = %d, want 0 before the worker runs", accepted.ChunkCount)
	}
	if accepted.MessageID == "" {
		t.Error("message_id must be returned so the caller can trace it")
	}
	if len(repo.chunks[accepted.ID]) != 0 {
		t.Fatal("chunks must not be written inside the HTTP request")
	}

	// 后台执行段。
	processPending(t, svc, repo)
	rec, env = doJSON(t, e, http.MethodGet, fmt.Sprintf("/api/v1/documents/%d", accepted.ID), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d", rec.Code)
	}
	var ready documentView
	if err := json.Unmarshal(env.Data, &ready); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if ready.Status != StatusReady || ready.ChunkCount != 1 {
		t.Fatalf("after processing: status = %s chunk_count = %d", ready.Status, ready.ChunkCount)
	}
}

// 重复导入同一份内容：200 + existed=true，而不是 409 或 201。
//
// 三种状态码的分工：201 新建、200 命中既有、409 保留给"撞了唯一索引却读不回
// 既有记录"这种已无法解释的情况。
func TestCreateDuplicateReturnsExisting(t *testing.T) {
	e, repo, _ := newTestEngine(t, 1<<20)
	content := []byte("# 标题\n\n正文内容。\n")

	first, _ := doUpload(t, e, "guide.md", content)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first status = %d, body = %s", first.Code, first.Body.String())
	}

	rec, env := doUpload(t, e, "copy.md", content)
	if rec.Code != http.StatusOK {
		t.Fatalf("duplicate status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var duplicate struct {
		ID      int64  `json:"id"`
		Title   string `json:"title"`
		Existed bool   `json:"existed"`
	}
	if err := json.Unmarshal(env.Data, &duplicate); err != nil {
		t.Fatalf("decode document: %v", err)
	}
	if !duplicate.Existed {
		t.Error("existed must be true for a duplicate import")
	}
	if duplicate.Title != "guide" {
		t.Errorf("title = %q, want the existing document's title", duplicate.Title)
	}
	if len(repo.docs) != 1 {
		t.Errorf("documents = %d, want 1", len(repo.docs))
	}

	// 笔记走同一条规则。
	noteBody := map[string]string{"content": "# 会议记录\n\n结论。\n"}
	if rec, _ := doJSON(t, e, http.MethodPost, "/api/v1/documents/note", noteBody); rec.Code != http.StatusAccepted {
		t.Fatalf("first note status = %d", rec.Code)
	}
	rec, env = doJSON(t, e, http.MethodPost, "/api/v1/documents/note", noteBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("duplicate note status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var duplicateNote struct {
		Existed bool `json:"existed"`
	}
	if err := json.Unmarshal(env.Data, &duplicateNote); err != nil {
		t.Fatalf("decode note: %v", err)
	}
	if !duplicateNote.Existed {
		t.Error("existed must be true for a duplicate note")
	}
}

func TestCreateFileRejectsUnsupportedType(t *testing.T) {
	e, _, _ := newTestEngine(t, 1<<20)

	rec, env := doUpload(t, e, "slides.pdf", []byte("%PDF-1.4"))
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want 415", rec.Code)
	}
	if env.Code != "UNSUPPORTED_MEDIA_TYPE" {
		t.Fatalf("code = %q", env.Code)
	}
}

func TestCreateFileRejectsMissingField(t *testing.T) {
	e, _, _ := newTestEngine(t, 1<<20)

	// 没有 file 字段的 multipart：必须给出明确提示，而不是 500。
	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents", nil)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=none")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCreateFileRejectsOversizedUpload(t *testing.T) {
	e, _, _ := newTestEngine(t, 8)

	rec, env := doUpload(t, e, "big.txt", []byte("123456789"))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	if env.Code != "PAYLOAD_TOO_LARGE" {
		t.Fatalf("code = %q", env.Code)
	}
}

func TestCreateNoteEndpoint(t *testing.T) {
	e, _, _ := newTestEngine(t, 1<<20)

	rec, env := doJSON(t, e, http.MethodPost, "/api/v1/documents/note", map[string]string{
		"content": "# 会议纪要\n\n下周交付。\n",
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var doc documentView
	if err := json.Unmarshal(env.Data, &doc); err != nil {
		t.Fatalf("decode document: %v", err)
	}
	if doc.Title != "会议纪要" || doc.SourceType != SourceNote || doc.MIME != MIMEMarkdown {
		t.Fatalf("unexpected document: %+v", doc)
	}
}

func TestCreateNoteRejectsEmptyContent(t *testing.T) {
	e, _, _ := newTestEngine(t, 1<<20)

	rec, env := doJSON(t, e, http.MethodPost, "/api/v1/documents/note", map[string]string{
		"content": "   \n\n",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if env.Code != "INVALID_ARGUMENT" {
		t.Fatalf("code = %q", env.Code)
	}
}

func TestCreateNoteRejectsMalformedJSON(t *testing.T) {
	e, _, _ := newTestEngine(t, 1<<20)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents/note", bytes.NewReader([]byte("not json")))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}
