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
		if !agent.IsSupportedStateVersion(state.Version) {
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
					(index < state.Cursor) != (item.Status != approval.StatusPending) || !matchesMCPApproval(step.Proposal, item) {
					return errors.New("approval does not match checkpoint step")
				}
				step.ApprovalID, step.Decision = item.ID, byID[item.ID]
				if step.Proposal.Target != nil {
					step.Proposal.Arguments = json.RawMessage(item.MCPArguments)
				}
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
