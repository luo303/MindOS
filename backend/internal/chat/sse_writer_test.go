package chat

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestSSEWriterSendsHeartbeatAndStopsAfterDone(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.GET("/stream", func(c *gin.Context) {
		writer := &sseWriter{c: c, heartbeatInterval: 5 * time.Millisecond}
		if err := writer.Start(); err != nil {
			t.Error(err)
			return
		}
		time.Sleep(20 * time.Millisecond)
		if err := writer.Done(DonePayload{}); err != nil {
			t.Error(err)
		}
	})
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if strings.Count(response.Body.String(), ": ping\n\n") < 2 || !strings.Contains(response.Body.String(), `"type":"done"`) {
		t.Fatalf("SSE body = %q, want heartbeat comments and done event", response.Body.String())
	}
}
