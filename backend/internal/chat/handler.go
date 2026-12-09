// 本文件是问答的 HTTP 入口：把 Emitter 实现成 SSE 写出器，并翻译启动期错误。
//
// 它只做协议：不判断该不该拒答、不解析引用、不碰数据库。
// 那些都在 service 里，这样同一套规则换成 WebSocket 或命令行时不用重写。
package chat

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/approval"
	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/httpx"
	"github.com/luo303/mindos/backend/internal/knowledge"
)

// Handler 提供 POST /ask。
type Handler struct {
	svc *Service
}

// NewHandler 创建 handler。依赖由 cmd/server 装配。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// askRequest 是问答请求体。
//
// ChatModelID 可省：省了按"默认 → 唯一一条 → 报错"的顺序解析。
type askRequest struct {
	Question         string  `json:"question" binding:"required"`
	ChatModelID      *int64  `json:"chat_model_id"`
	MCPConnectionIDs []int64 `json:"mcp_connection_ids" binding:"dive,gt=0"`
	UseEnabledMCP    bool    `json:"use_enabled_mcp"`
}

// Ask 是流式问答：POST /ask。
//
// 错误分两段处理：
//   - 第一个事件之前失败 → 正常的 JSON 错误（409/503/400），前端能按状态码处理；
//   - 已经开始推事件 → 只能补一个 error 事件，因为 HTTP 状态码已经发出去了。
//
// 这个分界由 sseWriter.started 判断，不靠猜"大概写到哪了"。
func (h *Handler) Ask(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	var req askRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("请输入问题后再发送"))
		return
	}

	writer := &sseWriter{c: c}
	err := h.svc.Ask(c.Request.Context(), p.UserID, AskInput{
		Question:    req.Question,
		ChatModelID: req.ChatModelID,
	}, writer)
	if err == nil {
		return
	}
	if writer.started {
		// 流已经开始，改不了状态码。发一个收尾错误，让前端停在"失败"而不是"成功"。
		_ = writer.Error("internal", "回答过程中出错，请重试", true)
		return
	}
	httpx.Fail(c, mapAskError(err))
}

// sseWriter 把 Emitter 实现成 SSE。
//
// 事件体是 {"type","seq","payload"}：与项目既有 SSE 约定一致，
// 前端按 seq 排序即可，不需要自己维护顺序。
type sseWriter struct {
	mu  sync.Mutex
	c   *gin.Context
	seq int
	// started 表示响应头已经写出：此后不能再改状态码，也不能再返回 JSON。
	started           bool
	heartbeatInterval time.Duration
	heartbeatStop     chan struct{}
	heartbeatDone     chan struct{}
}

type sseEvent struct {
	Type    string `json:"type"`
	Seq     int    `json:"seq"`
	Payload any    `json:"payload"`
}

func (w *sseWriter) Retrieval(items []RetrievalItem) error {
	return w.send("retrieval", gin.H{"hits": items})
}

func (w *sseWriter) AgentStatus(progress agent.ToolProgress) error {
	return w.send("agent_status", progress)
}

func (w *sseWriter) Delta(text string) error {
	return w.send("delta", gin.H{"text": text})
}

func (w *sseWriter) Verdict(status, reason string) error {
	return w.send("verdict", gin.H{"status": status, "reason": reason})
}

func (w *sseWriter) Citation(items []CitationItem) error {
	return w.send("citation", gin.H{"items": items})
}

func (w *sseWriter) Done(payload DonePayload) error {
	return w.send("done", payload)
}

func (w *sseWriter) Error(code, message string, retryable bool) error {
	return w.ErrorDetail(code, message, "", retryable)
}

// ErrorDetail 在错误事件里带上 request_id 和诊断摘要，便于用户/日志关联。
func (w *sseWriter) ErrorDetail(code, message, detail string, retryable bool) error {
	payload := gin.H{
		"code":       code,
		"message":    message,
		"retryable":  retryable,
		"request_id": httpx.RequestID(w.c),
	}
	if detail != "" {
		payload["detail"] = detail
	}
	return w.send("error", payload)
}

func (w *sseWriter) send(eventType string, payload any) error {
	w.mu.Lock()
	w.seq++
	// 先序列化再写：编码失败时不能把半条 JSON 推出去，
	// 前端按空行切分，半条会让后面所有事件错位。
	data, err := json.Marshal(sseEvent{Type: eventType, Seq: w.seq, Payload: payload})
	if err != nil {
		w.mu.Unlock()
		return fmt.Errorf("encode sse event %s: %w", eventType, err)
	}

	w.ensureStarted()
	var heartbeatDone chan struct{}
	if eventType == "done" || eventType == "error" {
		heartbeatDone = w.stopHeartbeatLocked()
	}
	_, writeErr := fmt.Fprintf(w.c.Writer, "data: %s\n\n", data)
	if writeErr == nil {
		// 必须显式 Flush：gin 默认会缓冲事件。
		w.c.Writer.Flush()
	}
	w.mu.Unlock()
	if heartbeatDone != nil {
		<-heartbeatDone
	}
	return writeErr
}

func (w *sseWriter) Start() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ensureStarted()
	if _, err := io.WriteString(w.c.Writer, ": ping\n\n"); err != nil {
		return err
	}
	w.c.Writer.Flush()
	if w.heartbeatStop != nil {
		return nil
	}
	interval := w.heartbeatInterval
	if interval <= 0 {
		interval = 10 * time.Second
	}
	w.heartbeatStop = make(chan struct{})
	w.heartbeatDone = make(chan struct{})
	go w.heartbeat(w.heartbeatStop, w.heartbeatDone, interval)
	return nil
}

func (w *sseWriter) heartbeat(stop, done chan struct{}, interval time.Duration) {
	defer close(done)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			w.mu.Lock()
			if w.heartbeatStop != stop {
				w.mu.Unlock()
				return
			}
			_, err := io.WriteString(w.c.Writer, ": ping\n\n")
			if err == nil {
				w.c.Writer.Flush()
			}
			if err != nil {
				close(stop)
				w.heartbeatStop = nil
				w.mu.Unlock()
				return
			}
			w.mu.Unlock()
		}
	}
}

func (w *sseWriter) stopHeartbeatLocked() chan struct{} {
	if w.heartbeatStop == nil {
		done := w.heartbeatDone
		w.heartbeatDone = nil
		return done
	}
	close(w.heartbeatStop)
	done := w.heartbeatDone
	w.heartbeatStop, w.heartbeatDone = nil, nil
	return done
}

func (w *sseWriter) ensureStarted() {
	if w.started {
		return
	}
	// http.Server.WriteTimeout 是整条响应的硬上限（从读完请求头到响应写完）。
	// 普通接口 20s 足够，但流式问答轻松超过它：到期后内核写缓冲直接报
	// i/o timeout，现象就是"发了 retrieval 之后连接被砍"。
	// SSE 的存活由单次模型调用超时与客户端断开负责，所以把这个请求的写截止清掉——
	// http.NewResponseController + SetWriteDeadline 是 Go 1.20 起官方支持的写法。
	// 只有这一个接口需要，普通接口仍受全局 WriteTimeout 保护。
	if err := http.NewResponseController(w.c.Writer).SetWriteDeadline(time.Time{}); err != nil {
		// 清不掉只是回到"有写超时"的旧行为，不该因此让整个问答失败。
		w.c.Error(fmt.Errorf("clear write deadline: %w", err))
	}
	header := w.c.Writer.Header()
	header.Set("Content-Type", "text/event-stream; charset=utf-8")
	header.Set("Cache-Control", "no-cache")
	header.Set("Connection", "keep-alive")
	// 关掉反向代理的响应缓冲，否则事件会攒着一起发，看起来像"卡了十秒然后瞬间出完"。
	header.Set("X-Accel-Buffering", "no")
	w.c.Writer.WriteHeader(http.StatusOK)
	w.started = true
}

// mapAskError 把启动期错误翻成 HTTP 错误码。
//
// 只覆盖"流开始之前"能遇到的错误：模型配置、向量配置、参数。
// 执行期错误在 service 里已经通过 Error 事件给出，不走这里。
func mapAskError(err error) error {
	switch {
	case errors.Is(err, ErrEmptyQuestion):
		return httpx.ErrInvalidArgument.WithMessage("请输入问题后再发送")
	case errors.Is(err, ErrQuestionTooLong):
		return httpx.ErrInvalidArgument.WithMessage("问题最多 %d 字，请缩短或拆成多条消息", maxQuestionRunes)
	case errors.Is(err, ErrApprovalPending):
		return httpx.ErrConflict.WithMessage("当前会话有待审批操作，请先处理审批")
	case errors.Is(err, ErrExternalUnavailable):
		return httpx.ErrConflict.WithMessage("MCP 连接或工具不可用，请检查设置")
	case errors.Is(err, errInvalidDecisions):
		return httpx.ErrInvalidArgument.WithMessage("请为本批每项操作各提交一个批准或拒绝决定")
	case errors.Is(err, errBatchBusy):
		return httpx.ErrConflict.WithMessage("这批审批正在处理，请稍后刷新")
	case errors.Is(err, errBatchClosed):
		return httpx.ErrConflict.WithMessage("这项审批已关闭或不能恢复，请刷新会话")
	case errors.Is(err, approval.ErrNotFound):
		return httpx.ErrNotFound.WithMessage("审批不存在")
	case errors.Is(err, ErrConversationNotFound):
		return httpx.ErrNotFound.WithMessage("会话不存在")
	case errors.Is(err, chatmodel.ErrNotConfigured):
		return httpx.ErrModelNotConfigured.WithMessage("先在设置页添加一条对话模型配置")
	case errors.Is(err, chatmodel.ErrNotSelected):
		return httpx.ErrModelNotSelected.WithMessage("有多条对话模型配置，请先在设置页选一条默认")
	case errors.Is(err, chatmodel.ErrNotFound):
		return httpx.ErrChatModelNotFound
	case errors.Is(err, chatmodel.ErrDecryptFailed):
		return httpx.ErrMasterKeyMismatch
	case errors.Is(err, knowledge.ErrEmbeddingNotConfigured):
		return httpx.ErrEmbeddingNotConfigured.WithMessage("先在 .env 配置 EMBEDDING_* 并补齐向量")
	default:
		if upstream := chatmodel.CallHTTPError(err); upstream != nil {
			return upstream
		}
		// 检索失败（数据库不可用等）走到这里。原始错误只进日志，
		// 不返回给客户端——它可能带 SQL 片段。
		return httpx.ErrInternal.Wrap(err)
	}
}
