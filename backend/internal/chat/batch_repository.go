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
)

const (
	batchPending       = "pending"
	batchResuming      = "resuming"
	batchContinued     = "continued"
	batchCompleted     = "completed"
	batchFailed        = "failed"
	batchExpired       = "expired"
	batchLease         = 180 * time.Second
	maxBatchStateBytes = 4 << 20
)

var (
	// ErrApprovalPending 表示会话中还有未收口的审批批次。
	ErrApprovalPending  = errors.New("conversation has a pending approval")
	errInvalidDecisions = errors.New("decisions must cover exactly this approval batch")
	errBatchBusy        = errors.New("approval batch is resuming")
	errBatchClosed      = errors.New("approval batch is closed")
)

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
	db               *gorm.DB
	approvals        *approval.Service
	validateExternal func(context.Context, *gorm.DB, int64, agent.ExternalTarget) error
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

// prepareAsk 在同一个事务中处理已过期的批次并追加用户消息。
func (repo *batchRepository) prepareAsk(ctx context.Context, owner, conversation int64, question string, extractModelID int64) (*Message, error) {
	var userMsg *Message
	err := approvalTx(ctx, repo.db, func(ctx context.Context, tx *gorm.DB) error {
		if err := lockConversation(tx, owner, conversation); err != nil {
			return err
		}
		conversations := NewConversationRepository(tx)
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
				if _, err := conversations.appendMessage(ctx, owner, conversation, RoleAssistant, state.Answer, nil, traceJSON(&state),
					new(ReasonCancelled), new("审批续答已中断。已执行的操作不会撤销。"), 0,
					turnCompletion{userMessageID: row.UserMessageID, eligible: false}); err != nil {
					return err
				}
			} else if err := conversations.abandonMemoryTurn(ctx, owner, conversation, row.UserMessageID); err != nil {
				return err
			}
			if err := repo.close(ctx, tx, &row, status, nil); err != nil {
				return err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		userMsg, err = conversations.appendMessage(ctx, owner, conversation, RoleUser, question, RawJSON("[]"), nil, nil, nil, extractModelID)
		return err
	})
	return userMsg, err
}

func (repo *batchRepository) pause(ctx context.Context, meta agent.RunMeta, prior *approvalBatch, state *agent.State) (DonePayload, error) {
	for _, step := range state.Steps {
		if step.Proposal != nil && step.Proposal.Target != nil {
			step.Proposal.ExternalArguments = string(step.Proposal.Arguments)
		}
	}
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
				Arguments: step.Proposal.Arguments, Target: mcpApprovalTarget(step.Proposal.Target), ExpiresAt: row.ExpiresAt}); err != nil {
				return err
			}
			if err := auditStep(ctx, tx, meta, row.Generation, step, "proposal", agent.ToolResult{Outcome: "pending"}); err != nil {
				return err
			}
		}
		done = row.done()
		done.AwaitingApproval, done.ApprovalBatchID = true, row.ID
		done.Trace = traceFromState(state)
		if prior != nil {
			return repo.close(ctx, tx, prior, batchContinued, &done)
		}
		return nil
	})
	return done, err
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
		if err := closeMCPWrites(tx, row); err != nil {
			return err
		}
		if err := repo.approvals.InTransaction(tx).CloseBatchItems(ctx, row.OwnerID, row.ConversationID, row.ID, status); err != nil {
			return err
		}
	}
	return requireOwned(batchQuery(tx, row.OwnerID, row.ConversationID, row.ID).Updates(map[string]any{
		"status": status, "state": nil, "response": response, "lease_until": nil, "partial_answer": "",
	}))
}
