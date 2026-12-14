package chat

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/approval"
	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/middleware"
)

// BatchDecision 是用户对一条提案的决定，不携带工具参数或执行结果。
type BatchDecision struct {
	ApprovalID int64  `json:"approval_id" binding:"required,gt=0"`
	Decision   string `json:"decision" binding:"required,oneof=approve reject"`
}

// DecideApprovalBatch 认领已经校验的整批决定，继续同一条问答运行。
func (s *Service) DecideApprovalBatch(ctx context.Context, owner, batchID int64, decisions []BatchDecision, emit Emitter) error {
	if s.batches == nil {
		return approval.ErrNotFound
	}
	row, state, replay, err := s.batches.claim(ctx, owner, batchID, decisions)
	if err != nil {
		return err
	}
	if replay != nil {
		return emit.Done(*replay)
	}
	start := time.Now()
	meta := row.meta()
	// 不因恢复重新打开原先未授权的记忆搜索；当前账号也可以已关闭它。
	meta.MemoryEnabled = meta.MemoryEnabled && s.memoryEnabled(ctx, owner, meta.ConversationID)
	if state.Version == 2 && s.external != nil {
		for _, tool := range state.ExternalTools {
			if s.external.Validate(ctx, owner, tool) == nil {
				meta.ExternalTools = append(meta.ExternalTools, tool)
			}
		}
	}
	registry := agent.NewRegistry()
	var partial strings.Builder
	partial.WriteString(state.Answer)
	resolved, runErr := s.models.Resolve(ctx, owner, &meta.ChatModelID)
	if runErr == nil {
		runCtx := agent.WithProgress(ctx, emit.AgentStatus)
		runner := s.builder.Build(resolved, meta, registry, state.Question, func(hits []agent.Numbered) {
			_ = emit.Retrieval(retrievalPayload(hits))
		})
		var result *agent.Result
		runErr = startSSE(emit)
		if runErr == nil {
			result, runErr = runner.Resume(runCtx, state, s.batches.journal(meta, row), func(delta string) error {
				partial.WriteString(delta)
				return emit.Delta(delta)
			})
		}
		if runErr == nil && result == nil {
			done, pauseErr := s.batches.pause(context.WithoutCancel(ctx), meta, row, state)
			if pauseErr == nil {
				return emit.Done(done)
			}
			runErr = pauseErr
		}
	}
	if errors.Is(runErr, errBatchBusy) {
		return runErr
	}
	// HTTP 断开也要收口，不回滚已提交的写入。若数据库不可用而未能收口，
	// 原决定和已提交游标仍在库里，租约到期后可重试。
	return s.finishBatch(ctx, row, state, registry, resolved, partial.String(), runErr, start, emit)
}

func (s *Service) finishBatch(ctx context.Context, row *approvalBatch, state *agent.State, registry *agent.Registry,
	resolved *chatmodel.Resolved, partial string, runErr error, start time.Time, emit Emitter,
) error {
	answer := state.Answer
	var code, message *string
	status, verdict := batchCompleted, VerdictAnswered
	var retryable bool
	if runErr != nil {
		status, verdict = batchFailed, VerdictFailed
		why, text, retry := classifyRunError(runErr)
		code, message, retryable = &why, &text, retry
		answer = partial
		if why == ReasonCancelled {
			verdict = VerdictCancelled
			if strings.TrimSpace(answer) == "" {
				answer = stoppedAnswer
			}
		}
		s.log.Warn("agent run failed", zap.String("request_id", middleware.RequestIDFromContext(ctx)),
			zap.Int64("approval_batch_id", row.ID), zap.String("error_code", why), zap.String("error_detail", errorDetail(runErr)), zap.Error(runErr))
	} else if strings.TrimSpace(answer) == "" {
		answer = "审批已处理。"
	}
	citations := citationsFromAnswer(answer, registry)
	run := &Run{OwnerID: row.OwnerID, ConversationID: &row.ConversationID, Question: state.Question, Answer: answer, RawAnswer: &answer,
		Verdict: verdict, VerdictReason: code, ErrorCode: code, Citations: marshalJSON(citations),
		Retrieved: marshalJSON(retrievedPayload(state.Hits, state.SQLAudits)), ChatModelID: &row.ChatModelID,
		PromptTokens: state.PromptTokens, CompletionTokens: state.CompletionTokens, LatencyMS: int(time.Since(start).Milliseconds())}
	if resolved != nil {
		run.Model = &resolved.Model
	}
	done := row.done()
	done.Trace = traceFromState(state)
	persistCtx := context.WithoutCancel(ctx)
	err := approvalTx(persistCtx, s.batches.db, func(ctx context.Context, tx *gorm.DB) error {
		if err := lockConversation(tx, row.OwnerID, row.ConversationID); err != nil {
			return err
		}
		var active approvalBatch
		if err := row.owned(tx).Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Take(&active).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errBatchBusy
			}
			return err
		}
		messageCode, messageText := code, message
		if verdict == VerdictCancelled {
			messageCode, messageText = nil, nil
		}
		saved, err := NewConversationRepository(tx).appendMessage(ctx, row.OwnerID, row.ConversationID, RoleAssistant, answer,
			marshalJSON(citations), traceJSON(state), messageCode, messageText, 0,
			turnCompletion{userMessageID: row.UserMessageID, eligible: runErr == nil})
		if err != nil {
			return err
		}
		if err := NewRepository(tx).Create(ctx, run); err != nil {
			return err
		}
		done.AssistantMessageID, done.RunID = saved.ID, run.ID
		done.PromptTokens, done.CompletionTokens, done.LatencyMS = run.PromptTokens, run.CompletionTokens, int64(run.LatencyMS)
		return s.batches.close(ctx, tx, row, status, &done)
	})
	if err != nil {
		return err
	}
	if runErr != nil {
		emitRunError(emit, *code, *message, errorDetail(runErr), retryable)
	} else {
		postCtx, cancel := context.WithTimeout(persistCtx, 5*time.Second)
		defer cancel()
		if err := s.convs.MaybeEnqueueSummary(postCtx, row.OwnerID, row.ConversationID); err != nil {
			s.log.Warn("enqueue summary after approval failed", zap.Error(err))
		}
		if err := s.models.Touch(postCtx, row.OwnerID, row.ChatModelID); err != nil {
			s.log.Warn("touch chat model after approval failed", zap.Error(err))
		}
		_ = emit.Verdict(VerdictAnswered, "")
		if len(citations) > 0 {
			_ = emit.Citation(citations)
		}
	}
	return emit.Done(done)
}

// ListApprovals 返回当前用户的待审批动作；可按会话过滤。
func (s *Service) ListApprovals(ctx context.Context, ownerID, conversationID int64, status string) ([]approval.Request, error) {
	if s.approvals == nil {
		return nil, nil
	}
	return s.approvals.ListByConversation(ctx, ownerID, conversationID, status)
}
