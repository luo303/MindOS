package chat

import (
	"context"

	"github.com/luo303/mindos/backend/internal/approval"
)

// ListApprovals 返回当前用户的待审批动作；可按会话过滤。
func (s *Service) ListApprovals(ctx context.Context, ownerID, conversationID int64, status string) ([]approval.Request, error) {
	if s.approvals == nil {
		return nil, nil
	}
	return s.approvals.ListByConversation(ctx, ownerID, conversationID, status)
}
