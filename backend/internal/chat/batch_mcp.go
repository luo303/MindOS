package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/approval"
	"github.com/luo303/mindos/backend/internal/middleware"
)

const (
	mcpInFlight    = "in_flight"
	mcpUnknown     = "unknown"
	mcpNotExecuted = "not_executed"
	mcpCompleted   = "completed"
)

type mcpReceipt struct {
	ApprovalID     int64 `gorm:"primaryKey"`
	OwnerID        int64
	ConversationID int64
	BatchID        int64
	Generation     int
	Status         string
	Outcome        string
	RequestID      string
}

func (mcpReceipt) TableName() string { return "mcp_write_receipts" }

func mcpApprovalTarget(target *agent.ExternalTarget) *approval.MCPTarget {
	if target == nil {
		return nil
	}
	raw, _ := json.Marshal(target)
	hash := sha256.Sum256(raw)
	return &approval.MCPTarget{ConnectionName: target.ConnectionName, Endpoint: target.Endpoint,
		ToolName: target.Name, BindingHash: hex.EncodeToString(hash[:])}
}

func matchesMCPApproval(proposal *agent.Proposal, item approval.Request) bool {
	if proposal.Target == nil {
		return item.MCPTarget == nil && item.MCPBindingHash == "" && item.MCPArguments == ""
	}
	expected := mcpApprovalTarget(proposal.Target)
	return item.MCPTarget != nil && item.MCPBindingHash == expected.BindingHash &&
		item.MCPTarget.ConnectionName == expected.ConnectionName && item.MCPTarget.Endpoint == expected.Endpoint &&
		item.MCPTarget.ToolName == expected.ToolName && item.MCPArguments != "" && item.MCPArguments == proposal.ExternalArguments
}

func receiptQuery(db *gorm.DB, row *approvalBatch) *gorm.DB {
	return db.Model(&mcpReceipt{}).Where("owner_id = ? AND conversation_id = ? AND batch_id = ?", row.OwnerID, row.ConversationID, row.ID)
}

func receiptStatus(db *gorm.DB, row *approvalBatch, approvalID int64) (string, error) {
	var receipt mcpReceipt
	err := receiptQuery(db, row).Select("status").Where("approval_id = ?", approvalID).Take(&receipt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return receipt.Status, err
}

func (repo *batchRepository) reserveMCP(ctx context.Context, row *approvalBatch, step agent.Step) (string, bool, error) {
	var status string
	var permit bool
	err := approvalTx(ctx, repo.db, func(ctx context.Context, tx *gorm.DB) error {
		if err := requireOwned(row.owned(tx).Update("lease_until", time.Now().UTC().Add(batchLease))); err != nil {
			return err
		}
		var err error
		status, err = receiptStatus(tx, row, step.ApprovalID)
		if err != nil || status != "" {
			return err
		}
		if repo.validateExternal == nil || step.ApprovalID <= 0 || step.Decision != "approve" ||
			step.Proposal == nil || step.Proposal.Target == nil || step.Proposal.Target.Policy != agent.ExternalApprovalRequired {
			return nil
		}
		items, err := repo.approvals.InTransaction(tx).BatchItems(ctx, row.OwnerID, row.ConversationID, row.ID)
		if err != nil {
			return err
		}
		valid := false
		for _, item := range items {
			if item.ID == step.ApprovalID && item.Status == approval.StatusPending && item.Decision != nil &&
				*item.Decision == "approve" && matchesMCPApproval(step.Proposal, item) &&
				item.ToolName == step.Call.Name && item.CallOrdinal != nil && *item.CallOrdinal == step.Ordinal &&
				item.ToolCallID != nil && *item.ToolCallID == step.Call.ID {
				valid = true
				break
			}
		}
		if !valid || repo.validateExternal(ctx, tx, row.OwnerID, *step.Proposal.Target) != nil {
			return nil
		}
		record := mcpReceipt{ApprovalID: step.ApprovalID, OwnerID: row.OwnerID, ConversationID: row.ConversationID,
			BatchID: row.ID, Generation: row.Generation, Status: mcpInFlight, RequestID: middleware.RequestIDFromContext(ctx)}
		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&record)
		if insert.Error != nil {
			return insert.Error
		}
		permit = insert.RowsAffected == 1
		if !permit {
			status, err = receiptStatus(tx, row, step.ApprovalID)
		}
		return err
	})
	return status, permit && err == nil, err
}

func (repo *batchRepository) executeMCP(ctx context.Context, meta agent.RunMeta, row *approvalBatch, state *agent.State,
	step agent.Step, prepare agent.ExternalPreflight, advance func(agent.ToolResult),
) error {
	start := time.Now()
	existing, err := receiptStatus(repo.db.WithContext(ctx), row, step.ApprovalID)
	if err != nil {
		return err
	}
	result := agent.ToolResult{Outcome: mcpNotExecuted, Content: "外部操作未发送，连接、授权或工具定义不可用。"}
	var permit bool
	if existing == "" && prepare != nil {
		invoke, closeCall, prepareErr := prepare(ctx)
		if prepareErr == nil {
			defer closeCall()
			callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			existing, permit, err = repo.reserveMCP(callCtx, row, step)
			if err != nil {
				return err
			}
			if permit {
				if callCtx.Err() == nil {
					result = invoke(callCtx)
					if result.Outcome != "ok" {
						result = unknownMCPResult()
					}
				}
			}
		}
	}
	if !permit {
		switch existing {
		case mcpInFlight, mcpUnknown:
			result = unknownMCPResult()
		case mcpCompleted:
			result = agent.ToolResult{Outcome: "ok", Content: "外部操作已确认完成，未再次发送。"}
		}
	}
	result.LatencyMS = time.Since(start).Milliseconds()
	return approvalTx(context.WithoutCancel(ctx), repo.db, func(ctx context.Context, tx *gorm.DB) error {
		if err := requireOwned(row.owned(tx).Update("lease_until", time.Now().UTC().Add(batchLease))); err != nil {
			return err
		}
		status, receipt := approval.StatusFailed, mcpNotExecuted
		switch result.Outcome {
		case "ok":
			status, receipt = approval.StatusCompleted, mcpCompleted
		case mcpUnknown:
			status, receipt = approval.StatusUnknown, mcpUnknown
		}
		if permit || existing == mcpInFlight {
			query := receiptQuery(tx, row).Where("approval_id = ? AND status = ?", step.ApprovalID, mcpInFlight)
			if permit {
				query = query.Where("generation = ?", row.Generation)
			}
			if err := requireOwned(query.Updates(map[string]any{"status": receipt, "finished_at": time.Now().UTC(), "outcome": result.Outcome})); err != nil {
				return err
			}
		} else if existing == "" {
			if err := tx.Create(&mcpReceipt{ApprovalID: step.ApprovalID, OwnerID: row.OwnerID,
				ConversationID: row.ConversationID, BatchID: row.ID, Generation: row.Generation,
				Status: receipt, Outcome: result.Outcome}).Error; err != nil {
				return err
			}
			if err := receiptQuery(tx, row).Where("approval_id = ?", step.ApprovalID).Update("finished_at", time.Now().UTC()).Error; err != nil {
				return err
			}
		}
		if err := repo.approvals.InTransaction(tx).FinishBatchItem(ctx, meta.OwnerID, meta.ConversationID, row.ID,
			step.ApprovalID, step.Decision, status, result.Outcome); err != nil {
			return err
		}
		if err := auditStep(ctx, tx, meta, row.Generation, step, "execute", result); err != nil {
			return err
		}
		advance(result)
		return saveBatchState(tx, row, state)
	})
}

func unknownMCPResult() agent.ToolResult {
	return agent.ToolResult{Outcome: mcpUnknown, Content: "外部操作结果未知，请到目标系统核对，不要直接重试。"}
}

func closeMCPWrites(tx *gorm.DB, row *approvalBatch) error {
	receipts := receiptQuery(tx, row).Where("status = ?", mcpInFlight)
	ids := receipts.Session(&gorm.Session{}).Select("approval_id")
	approvals := tx.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).Model(&approval.Request{}).
		Where("owner_id = ? AND conversation_id = ? AND batch_id = ? AND status = ?", row.OwnerID, row.ConversationID, row.ID, approval.StatusPending).
		Where("id IN (?)", ids)
	if err := approvals.Updates(map[string]any{"status": approval.StatusUnknown, "result": approval.JSON{"outcome": mcpUnknown}}).Error; err != nil {
		return err
	}
	return receipts.Updates(map[string]any{"status": mcpUnknown, "finished_at": time.Now().UTC(), "outcome": mcpUnknown}).Error
}
