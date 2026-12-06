package chat

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/approval"
	"github.com/luo303/mindos/backend/internal/middleware"
	"github.com/luo303/mindos/backend/internal/todo"
)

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
		journal.External = func(ctx context.Context, state *agent.State, step agent.Step, prepare agent.ExternalPreflight, advance func(agent.ToolResult)) error {
			return repo.executeMCP(ctx, meta, claimed, state, step, prepare, advance)
		}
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
