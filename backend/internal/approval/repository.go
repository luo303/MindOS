package approval

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
)

var ErrNotFound = errors.New("approval not found")

type Repository struct{ db *gorm.DB }

func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

func (r *Repository) Create(ctx context.Context, req *Request) error {
	if err := r.db.WithContext(ctx).Create(req).Error; err != nil {
		return fmt.Errorf("create approval: %w", err)
	}
	return nil
}

// ListByConversation 返回会话的审批历史；status 为空或 all 时不过滤。
func (r *Repository) ListByConversation(ctx context.Context, ownerID, conversationID int64, status string) ([]Request, error) {
	// 完整的审批卡片需要提案参数和状态；快照从不参加这个投影。
	query := r.db.WithContext(ctx).Model(&Request{}).
		Select(`agent_approvals.*,
			CASE WHEN batch.status IN ('pending', 'resuming') AND batch.expires_at <= now() THEN 'expired'
			WHEN batch.status = 'resuming' AND batch.lease_until <= now() THEN 'retryable'
			ELSE batch.status END AS batch_status,
			CASE WHEN receipt.status = 'in_flight' AND receipt.generation = batch.generation AND batch.lease_until > now() THEN 'executing'
			WHEN receipt.status = 'in_flight' THEN 'unknown'
			WHEN agent_approvals.status = 'pending' AND agent_approvals.expires_at <= now()
			THEN 'expired' ELSE agent_approvals.status END AS status,
			COALESCE((SELECT count(*) FROM agent_approvals AS sibling
			WHERE sibling.owner_id = agent_approvals.owner_id AND sibling.batch_id = batch.id), 0) AS batch_size,
			COALESCE(batch.partial_answer, agent_approvals.partial_answer) AS partial_answer`).
		Joins("LEFT JOIN agent_approval_batches AS batch ON batch.id = agent_approvals.batch_id AND batch.owner_id = agent_approvals.owner_id AND batch.conversation_id = agent_approvals.conversation_id").
		Joins("LEFT JOIN mcp_write_receipts AS receipt ON receipt.approval_id = agent_approvals.id AND receipt.owner_id = agent_approvals.owner_id AND receipt.conversation_id = agent_approvals.conversation_id AND receipt.batch_id = agent_approvals.batch_id").
		Where("agent_approvals.owner_id = ? AND agent_approvals.conversation_id = ?", ownerID, conversationID)
	if status != "" && status != "all" {
		query = query.Where("agent_approvals.status = ?", status)
	}
	if status == StatusPending {
		query = query.Where("agent_approvals.expires_at > now() AND (batch.id IS NULL OR batch.status = 'pending')")
	}
	var out []Request
	if err := query.Order(`(batch.status IN ('pending', 'resuming')) DESC NULLS LAST,
		COALESCE(batch.created_at, agent_approvals.created_at) DESC,
		agent_approvals.batch_position ASC NULLS LAST, agent_approvals.id ASC`).Limit(200).Find(&out).Error; err != nil {
		return nil, fmt.Errorf("list conversation approvals: %w", err)
	}
	return out, nil
}
