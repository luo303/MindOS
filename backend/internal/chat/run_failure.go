package chat

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/knowledge"
	"github.com/luo303/mindos/backend/internal/middleware"
)

// stoppedAnswer 是用户主动停止且还没产生任何正文时的占位。
// 它按正常 assistant 消息落库，刷新后不会变成失败卡片。
const stoppedAnswer = "已停止生成。"

// finishFailed 保存失败或取消的轮次，并通过 SSE 返回可读原因。
func (s *Service) finishFailed(
	ctx context.Context, ownerID int64, emit Emitter, start time.Time,
	question string, resolved *chatmodel.Resolved, partial string, state *agent.State, runErr error,
	conversationID *int64, userMessageID int64,
) error {
	code, message, retryable := classifyRunError(runErr)
	detail := errorDetail(runErr)
	s.log.Warn("agent run failed",
		zap.String("request_id", middleware.RequestIDFromContext(ctx)),
		zap.Int64("chat_model_id", resolved.ID),
		zap.String("error_code", code),
		zap.String("error_detail", detail),
		zap.Error(runErr),
	)

	persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer persistCancel()

	verdict := VerdictFailed
	if code == ReasonCancelled {
		verdict = VerdictCancelled
	}

	// 取消的轮次以普通消息保存，失败的轮次保留错误字段供刷新后展示。
	var assistantMessageID int64
	if conversationID != nil {
		content, messageCode, messageText := partial, &code, &message
		logMessage := "save failed assistant message failed"
		if verdict == VerdictCancelled {
			messageCode, messageText = nil, nil
			logMessage = "save stopped assistant message failed"
			if strings.TrimSpace(content) == "" {
				content = stoppedAnswer
			}
		}
		saved, saveErr := s.convs.appendMessage(
			persistCtx, ownerID, *conversationID, RoleAssistant, content, marshalJSON(nil), traceJSON(state), messageCode, messageText, 0, turnCompletion{userMessageID: userMessageID})
		if saveErr != nil {
			s.log.Warn(logMessage, zap.Int64("conversation_id", *conversationID), zap.Error(saveErr))
		} else {
			assistantMessageID = saved.ID
		}
	}

	run := &Run{
		OwnerID:        ownerID,
		ConversationID: conversationID,
		Question:       question,
		Answer:         partial,
		RawAnswer:      new(partial),
		Verdict:        verdict,
		VerdictReason:  new(code),
		Citations:      marshalJSON(nil),
		Retrieved:      marshalJSON(nil),
		ChatModelID:    new(resolved.ID),
		Model:          new(resolved.Model),
		LatencyMS:      int(time.Since(start).Milliseconds()),
		ErrorCode:      new(code),
	}
	runID := s.saveRun(persistCtx, run)

	done := DonePayload{
		RunID:              runID,
		ChatModelID:        resolved.ID,
		LatencyMS:          int64(run.LatencyMS),
		UserMessageID:      userMessageID,
		AssistantMessageID: assistantMessageID,
		Trace:              traceFromState(state),
	}
	if conversationID != nil {
		done.ConversationID = *conversationID
	}
	emitRunError(emit, code, message, detail, retryable)
	_ = emit.Done(done)
	return nil
}

// classifyRunError 返回稳定错误码、用户文案和是否可重试。
func classifyRunError(err error) (code, message string, retryable bool) {
	var failure *chatmodel.CallError
	if errors.As(err, &failure) {
		return failure.Code, failure.Message, failure.Retryable
	}
	switch {
	case errors.Is(err, context.Canceled):
		return ReasonCancelled, "已停止生成", false
	case errors.Is(err, context.DeadlineExceeded):
		return ReasonTimeout, "回答超时了，可以重试，或把问题拆小一些", true
	case errors.Is(err, agent.ErrContextWindowExceeded):
		return "context_window_exceeded", "本次请求超出模型的上下文容量。可以缩小任务范围、停用用不到的 MCP 工具，或选用更大窗口的模型。", false
	case errors.Is(err, agent.ErrBudgetExceeded):
		return ReasonBudget, "本次问答超出预算，已停止", false
	case errors.Is(err, knowledge.ErrEmbeddingNotConfigured):
		return "embedding_not_configured", "向量模型未配置，请先在 .env 配置 EMBEDDING_*", false
	}

	return ReasonUpstreamError, "生成回答失败，请稍后重试", true
}

// errorDetail 只返回已知安全的诊断。其他错误可能含 SQL、工具输入或请求内容，
// 前端用 request_id 关联服务端日志，不直接展示底层错误。
func errorDetail(err error) string {
	var failure *chatmodel.CallError
	if errors.As(err, &failure) {
		return failure.Error()
	}
	return ""
}
