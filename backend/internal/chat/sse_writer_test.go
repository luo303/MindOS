package chat

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/agent"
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

// 思考过程的增量与收尾共用 agent_status/done 事件；前端依赖这些字段渲染时间线。
func TestSSEWriterCarriesAgentTrace(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.GET("/trace", func(c *gin.Context) {
		writer := &sseWriter{c: c}
		if err := writer.AgentStatus(agent.ToolProgress{
			Kind: "tool_ended", Tool: "search_knowledge", CallID: "c1", Iteration: 2,
			Status: "ok", Summary: "找到 2 个匹配片段", DurationMS: 320,
			Stats: &agent.ProgressStats{Rounds: 2, ToolCalls: 1, ElapsedMS: 1500},
		}); err != nil {
			t.Error(err)
			return
		}
		if err := writer.AgentStatus(agent.ToolProgress{
			Kind: agent.TraceKindThinkingDelta, Iteration: 2, Source: "reasoning", Text: "再核对",
		}); err != nil {
			t.Error(err)
			return
		}
		if err := writer.AgentStatus(agent.ToolProgress{
			Kind: "thinking", Iteration: 2, Source: "reasoning", Text: "再核对一下",
		}); err != nil {
			t.Error(err)
			return
		}
		_ = writer.Done(DonePayload{Trace: &TracePayload{
			Rounds: 2, ToolCalls: 1, ElapsedMS: 1500,
			Items: []agent.TraceItem{{Kind: agent.TraceKindThinking, Iteration: 1, Source: agent.TraceSourceContent, Text: "先查资料"}},
		}})
	})
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/trace", nil))
	body := response.Body.String()
	for _, want := range []string{
		`"type":"agent_status"`,
		`"kind":"tool_ended"`,
		`"tool":"search_knowledge"`,
		`"iteration":2`,
		`"summary":"找到 2 个匹配片段"`,
		`"duration_ms":320`,
		`"stats":{"rounds":2,"tool_calls":1,"elapsed_ms":1500}`,
		`"kind":"thinking_delta"`,
		`"text":"再核对"`,
		`"kind":"thinking"`,
		`"source":"reasoning"`,
		`"text":"再核对一下"`,
		`"type":"done"`,
		`"trace":{"rounds":2,"tool_calls":1,"elapsed_ms":1500`,
		`"items":[{"kind":"thinking","iteration":1,"source":"content","text":"先查资料"}]`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("SSE body %q missing %s", body, want)
		}
	}
}
