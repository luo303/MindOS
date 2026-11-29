package httpx

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestFailKeepsInternalCauseOutOfResponse(t *testing.T) {
	const requestID = "req-example"
	const privateCause = "storage connection to private.internal failed"
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set(RequestIDKey, requestID)
	Fail(ctx, errors.New(privateCause))

	var body Envelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusInternalServerError || body.Code != "INTERNAL" || body.RequestID != requestID || body.Message != "系统暂时无法完成此操作，请稍后重试" {
		t.Fatalf("unexpected error response: status=%d body=%+v", recorder.Code, body)
	}
	if strings.Contains(recorder.Body.String(), privateCause) || !strings.Contains(ctx.Errors.String(), privateCause) {
		t.Fatal("internal cause should only be available to the request logger")
	}
}
