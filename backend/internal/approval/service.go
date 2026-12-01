package approval

import (
	"context"
	"time"
)

// DefaultTTL 是待审批动作的保留期；用户隔天回来仍能审批。
const DefaultTTL = 7 * 24 * time.Hour

type Service struct {
	repo *Repository
	ttl  time.Duration
}

func NewService(repo *Repository) *Service {
	return &Service{repo: repo, ttl: DefaultTTL}
}

func (s *Service) ListByConversation(ctx context.Context, ownerID, conversationID int64, status string) ([]Request, error) {
	return s.repo.ListByConversation(ctx, ownerID, conversationID, status)
}
