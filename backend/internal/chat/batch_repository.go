package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/approval"
	"github.com/luo303/mindos/backend/internal/middleware"
	"github.com/luo303/mindos/backend/internal/todo"
)

const (
	batchPending   = "pending"
	batchResuming  = "resuming"
	batchContinued = "continued"
	batchCompleted = "completed"
	batchFailed    = "failed"
	batchExpired   = "expired"
	// 大于单次模型调用的 60 秒；在每次受限外部调用前刷新。
	batchLease         = 90 * time.Second
	maxBatchStateBytes = 4 << 20
)

var (
	errInvalidDecisions = errors.New("decisions must cover exactly this approval batch")
	errBatchBusy        = errors.New("approval batch is resuming")
	errBatchClosed      = errors.New("approval batch is closed")
)

// BatchDecision 是用户对一条提案的决定，不携带工具参数或执行结果。
type BatchDecision struct {
	ApprovalID int64  `json:"approval_id" binding:"required,gt=0"`
	Decision   string `json:"decision" binding:"required,oneof=approve reject"`
}

type approvalBatch struct {
	ID             int64
	OwnerID        int64
	ConversationID int64
	UserMessageID  int64
	ChatModelID    int64
	RunKey         string
	Status         string
	State          RawJSON `gorm:"type:jsonb"`
	PartialAnswer  string
	MemoryEnabled  bool
	Generation     int
	LeaseUntil     *time.Time
	ExpiresAt      time.Time
	Response       RawJSON `gorm:"type:jsonb"`
	CreatedAt      time.Time
}

func (approvalBatch) TableName() string { return "agent_approval_batches" }

type batchRepository struct {
	db        *gorm.DB
	approvals *approval.Service
}

func approvalTx(ctx context.Context, db *gorm.DB, fn func(context.Context, *gorm.DB) error) error {
	txCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return db.WithContext(txCtx).Transaction(func(tx *gorm.DB) error { return fn(txCtx, tx) })
}

func lockConversation(tx *gorm.DB, owner, conversation int64) error {
	var row Conversation
	err := tx.Select("id").Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).
		Where("owner_id = ? AND id = ?", owner, conversation).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrConversationNotFound
	}
	return err
}

func batchQuery(tx *gorm.DB, owner, conversation, id int64) *gorm.DB {
	return tx.Model(&approvalBatch{}).Where("owner_id = ? AND conversation_id = ? AND id = ?", owner, conversation, id)
}

func (row *approvalBatch) owned(tx *gorm.DB) *gorm.DB {
	return batchQuery(tx, row.OwnerID, row.ConversationID, row.ID).
		Where("status = ? AND generation = ? AND lease_until > now()", batchResuming, row.Generation)
}

func (row *approvalBatch) meta() agent.RunMeta {
	return agent.RunMeta{OwnerID: row.OwnerID, ConversationID: row.ConversationID, UserMessageID: row.UserMessageID,
		ChatModelID: row.ChatModelID, CheckpointID: row.RunKey, MemoryEnabled: row.MemoryEnabled}
}

func (row *approvalBatch) done() DonePayload {
	return DonePayload{ConversationID: row.ConversationID, UserMessageID: row.UserMessageID, ChatModelID: row.ChatModelID}
}

func requireOwned(update *gorm.DB) error {
	if update.Error != nil {
		return update.Error
	}
	if update.RowsAffected != 1 {
		return errBatchBusy
	}
	return nil
}

func (repo *batchRepository) prepareAsk(ctx context.Context, owner, conversation int64, appendUser func(context.Context, *gorm.DB) error) error {
	return approvalTx(ctx, repo.db, func(ctx context.Context, tx *gorm.DB) error {
		if err := lockConversation(tx, owner, conversation); err != nil {
			return err
		}
		var row approvalBatch
		err := tx.Where("owner_id = ? AND conversation_id = ? AND status IN ?", owner, conversation, []string{batchPending, batchResuming}).
			Clauses(clause.Locking{Strength: "UPDATE"}).Take(&row).Error
		if err == nil {
			now := time.Now().UTC()
			if row.ExpiresAt.After(now) || row.Status == batchResuming && row.LeaseUntil != nil && row.LeaseUntil.After(now) {
				return ErrApprovalPending
			}
			status := batchExpired
			if row.Status == batchResuming {
				status = batchFailed
				var state agent.State
				if err := json.Unmarshal(row.State, &state); err != nil {
					return err
				}
				conversations := NewConversationRepository(tx)
				if _, err := conversations.appendMessage(ctx, owner, conversation, RoleAssistant, state.Answer, nil,
					stringPtr(ReasonCancelled), stringPtr("审批续答已中断。已执行的操作不会撤销。"), 0,
					turnCompletion{userMessageID: row.UserMessageID, eligible: false}); err != nil {
					return err
				}
			} else if err := NewConversationRepository(tx).abandonMemoryTurn(ctx, owner, conversation, row.UserMessageID); err != nil {
				return err
			}
			if err := repo.close(ctx, tx, &row, status, nil); err != nil {
				return err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return appendUser(ctx, tx)
	})
}

func (repo *batchRepository) pause(ctx context.Context, meta agent.RunMeta, prior *approvalBatch, state *agent.State) (DonePayload, error) {
	row := approvalBatch{OwnerID: meta.OwnerID, ConversationID: meta.ConversationID, UserMessageID: meta.UserMessageID,
		ChatModelID: meta.ChatModelID, RunKey: meta.CheckpointID, MemoryEnabled: meta.MemoryEnabled, Status: batchPending,
		ExpiresAt: time.Now().UTC().Add(approval.DefaultTTL), PartialAnswer: state.Answer}
	serialized, err := encodeBatchState(state)
	if err != nil {
		return DonePayload{}, err
	}
	row.State = RawJSON(serialized)
	proposals := state.Proposals()
	if len(proposals) == 0 || row.ConversationID <= 0 {
		return DonePayload{}, errors.New("empty or unbound approval batch")
	}
	var done DonePayload
	err = approvalTx(ctx, repo.db, func(ctx context.Context, tx *gorm.DB) error {
		if err := lockConversation(tx, row.OwnerID, row.ConversationID); err != nil {
			return err
		}
		approvals := repo.approvals.InTransaction(tx)
		if prior != nil {
			if err := requireOwned(prior.owned(tx).Updates(map[string]any{"status": batchContinued, "state": nil, "lease_until": nil, "partial_answer": ""})); err != nil {
				return err
			}
		}
		if err := tx.Omit("Response").Create(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrDuplicatedKey) {
				return ErrApprovalPending
			}
			return err
		}
		for index, step := range proposals {
			if step.ApprovalID != 0 || step.Decision != "" {
				return errors.New("approval batch contains an already authorized step")
			}
			if err := approvals.CreateBatchItem(ctx, approval.BatchItem{OwnerID: row.OwnerID, ConversationID: row.ConversationID,
				UserMessageID: row.UserMessageID, ChatModelID: row.ChatModelID, BatchID: row.ID, Position: index + 1,
				Ordinal: step.Ordinal, CallID: step.Call.ID, Tool: step.Call.Name, Summary: step.Proposal.Summary,
				Arguments: step.Proposal.Arguments, ExpiresAt: row.ExpiresAt}); err != nil {
				return err
			}
			if err := auditStep(ctx, tx, meta, row.Generation, step, "proposal", agent.ToolResult{Outcome: "pending"}); err != nil {
				return err
			}
		}
		done = row.done()
		done.AwaitingApproval, done.ApprovalBatchID = true, row.ID
		if prior != nil {
			return repo.close(ctx, tx, prior, batchContinued, &done)
		}
		return nil
	})
	return done, err
}

func decisionsByID(decisions []BatchDecision) (map[int64]string, error) {
	byID := make(map[int64]string, len(decisions))
	if len(decisions) == 0 || len(decisions) > agent.DefaultLimits().MaxToolCalls {
		return nil, errInvalidDecisions
	}
	for _, item := range decisions {
		if item.ApprovalID <= 0 || item.Decision != "approve" && item.Decision != "reject" || byID[item.ApprovalID] != "" {
			return nil, errInvalidDecisions
		}
		byID[item.ApprovalID] = item.Decision
	}
	return byID, nil
}

func (repo *batchRepository) claim(ctx context.Context, owner, id int64, decisions []BatchDecision) (*approvalBatch, *agent.State, *DonePayload, error) {
	byID, err := decisionsByID(decisions)
	if err != nil {
		return nil, nil, nil, err
	}
	var row approvalBatch
	var state agent.State
	var replay *DonePayload
	err = approvalTx(ctx, repo.db, func(ctx context.Context, tx *gorm.DB) error {
		if err := tx.Model(&approvalBatch{}).Select("conversation_id").Where("owner_id = ? AND id = ?", owner, id).Take(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return approval.ErrNotFound
			}
			return err
		}
		// 恢复、下一轮提问、最终落库始终按会话→批次的顺序锁行。
		if err := lockConversation(tx, owner, row.ConversationID); err != nil {
			return err
		}
		if err := batchQuery(tx, owner, row.ConversationID, id).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&row).Error; err != nil {
			return err
		}
		approvals := repo.approvals.InTransaction(tx)
		items, err := approvals.BatchItems(ctx, owner, row.ConversationID, row.ID)
		if err != nil {
			return err
		}
		if len(byID) != len(items) {
			return errInvalidDecisions
		}
		for _, item := range items {
			if byID[item.ID] == "" || item.Decision != nil && *item.Decision != byID[item.ID] {
				return errInvalidDecisions
			}
		}
		now := time.Now().UTC()
		switch row.Status {
		case batchContinued, batchCompleted:
			replay = &DonePayload{}
			return json.Unmarshal(row.Response, replay)
		case batchResuming:
			if row.LeaseUntil != nil && row.LeaseUntil.After(now) {
				return errBatchBusy
			}
		case batchPending:
		default:
			return errBatchClosed
		}
		if !row.ExpiresAt.After(now) {
			return errBatchClosed
		}
		if len(row.State) > maxBatchStateBytes {
			return errBatchClosed
		}
		if err := json.Unmarshal(row.State, &state); err != nil {
			return fmt.Errorf("read agent state: %w", err)
		}
		if state.Version != 1 {
			return errors.New("unsupported agent state version")
		}
		byOrdinal := make(map[int]approval.Request, len(items))
		for _, item := range items {
			if item.CallOrdinal == nil || item.ToolCallID == nil || row.Status != batchPending && item.Decision == nil {
				return errors.New("approval record is incomplete")
			}
			byOrdinal[*item.CallOrdinal] = item
			if row.Status == batchPending {
				if err := approvals.SetBatchDecision(ctx, owner, row.ConversationID, row.ID, item.ID, byID[item.ID]); err != nil {
					return err
				}
			}
		}
		matched := 0
		for index := range state.Steps {
			step := &state.Steps[index]
			if item, ok := byOrdinal[step.Ordinal]; ok {
				if step.Proposal == nil || *item.ToolCallID != step.Call.ID || item.ToolName != step.Call.Name ||
					(index < state.Cursor) != (item.Status != approval.StatusPending) {
					return errors.New("approval does not match checkpoint step")
				}
				step.ApprovalID, step.Decision = item.ID, byID[item.ID]
				matched++
			} else if step.ApprovalID != 0 || step.Decision != "" {
				return errors.New("checkpoint contains a decision from another batch")
			}
		}
		if row.Status == batchPending && matched != len(items) {
			return errors.New("checkpoint does not cover pending batch")
		}
		row.Generation++
		row.Status = batchResuming
		serialized, err := encodeBatchState(&state)
		if err != nil {
			return err
		}
		return requireOwned(batchQuery(tx, owner, row.ConversationID, row.ID).Updates(map[string]any{
			"status": row.Status, "generation": row.Generation, "lease_until": now.Add(batchLease), "state": RawJSON(serialized),
		}))
	})
	return &row, &state, replay, err
}

func (repo *batchRepository) journal(meta agent.RunMeta, claimed *approvalBatch) agent.Journal {
	if repo == nil {
		return agent.Journal{}
	}
	journal := agent.Journal{Commit: func(ctx context.Context, state *agent.State, step agent.Step, execute func(context.Context) (agent.ToolResult, error)) error {
		return approvalTx(ctx, repo.db, func(ctx context.Context, tx *gorm.DB) error {
			generation := 0
			if claimed != nil {
				generation = claimed.Generation
				if err := requireOwned(claimed.owned(tx).Update("lease_until", time.Now().UTC().Add(batchLease))); err != nil {
					return err
				}
			}
			if step.ApprovalID != 0 && claimed == nil {
				return errors.New("tool has no claimed approval batch")
			}
			result, err := execute(todo.WithWriteTransaction(ctx, tx))
			if err != nil {
				return err
			}
			if err := auditStep(ctx, tx, meta, generation, step, "execute", result); err != nil {
				return err
			}
			if claimed == nil {
				return nil
			}
			if step.ApprovalID != 0 {
				status := approval.StatusCompleted
				switch result.Outcome {
				case "rejected":
					status = approval.StatusRejected
				case "failed":
					status = approval.StatusFailed
				}
				if err := repo.approvals.InTransaction(tx).FinishBatchItem(ctx, meta.OwnerID, meta.ConversationID, claimed.ID,
					step.ApprovalID, step.Decision, status, result.Outcome); err != nil {
					return err
				}
			}
			return saveBatchState(tx, claimed, state)
		})
	}}
	if claimed != nil {
		journal.Save = func(ctx context.Context, state *agent.State) error {
			return approvalTx(ctx, repo.db, func(_ context.Context, tx *gorm.DB) error {
				return saveBatchState(tx, claimed, state)
			})
		}
	}
	return journal
}

func saveBatchState(tx *gorm.DB, row *approvalBatch, state *agent.State) error {
	encoded, err := encodeBatchState(state)
	if err != nil {
		return err
	}
	return requireOwned(row.owned(tx).Updates(map[string]any{
		"state": RawJSON(encoded), "partial_answer": state.Answer, "lease_until": time.Now().UTC().Add(batchLease),
	}))
}

func encodeBatchState(state *agent.State) ([]byte, error) {
	encoded, err := json.Marshal(state)
	if len(encoded) > maxBatchStateBytes {
		return nil, fmt.Errorf("approval checkpoint exceeds %d bytes: %w", maxBatchStateBytes, agent.ErrBudgetExceeded)
	}
	return encoded, err
}

func (repo *batchRepository) close(ctx context.Context, tx *gorm.DB, row *approvalBatch, status string, done *DonePayload) error {
	var response any
	if done != nil {
		response = marshalJSON(done)
	}
	if status == batchFailed || status == batchExpired {
		if err := repo.approvals.InTransaction(tx).CloseBatchItems(ctx, row.OwnerID, row.ConversationID, row.ID, status); err != nil {
			return err
		}
	}
	return requireOwned(batchQuery(tx, row.OwnerID, row.ConversationID, row.ID).Updates(map[string]any{
		"status": status, "state": nil, "response": response, "lease_until": nil, "partial_answer": "",
	}))
}

func auditStep(ctx context.Context, tx *gorm.DB, meta agent.RunMeta, generation int, step agent.Step, phase string, result agent.ToolResult) error {
	var conversationID *int64
	if meta.ConversationID > 0 {
		conversationID = &meta.ConversationID
	}
	return tx.Table("tool_audits").Create(map[string]any{
		"owner_id": meta.OwnerID, "conversation_id": conversationID, "checkpoint_id": meta.CheckpointID,
		"call_ordinal": step.Ordinal, "generation": generation, "tool_name": truncateRunes(step.Call.Name, 80), "phase": phase,
		"outcome": result.Outcome, "latency_ms": result.LatencyMS, "result_count": 0, "request_id": middleware.RequestIDFromContext(ctx),
	}).Error
}
