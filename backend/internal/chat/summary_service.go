package chat

import (
	"context"

	"go.uber.org/zap"

	"github.com/luo303/mindos/backend/internal/agent"
)

// SummarizeConversation 执行一次滚动摘要任务。
//
// 认领在短事务里完成；模型调用在事务外；提交前再次校验认领，
// 防止两个 worker 同时写同一版本。
func (s *Service) SummarizeConversation(ctx context.Context, ownerID, conversationID int64) error {
	claim, err := s.convs.ClaimSummary(ctx, ownerID, conversationID)
	if err != nil {
		return err
	}
	if claim == nil {
		return nil
	}
	target, err := s.models.Resolve(ctx, ownerID, nil)
	if err != nil {
		_ = s.convs.ReleaseSummary(ctx, conversationID, int64(claim.BatchToSeq))
		s.log.Warn("summary model unavailable", zap.Int64("conversation_id", conversationID), zap.Error(err))
		return nil
	}
	messages := make([]agent.SummaryMessage, 0, len(claim.Messages))
	for _, msg := range claim.Messages {
		messages = append(messages, agent.SummaryMessage{Role: msg.Role, Content: msg.Content})
	}
	summary, err := agent.Summarize(ctx, target, claim.Previous, messages)
	if err != nil {
		_ = s.convs.ReleaseSummary(ctx, conversationID, int64(claim.BatchToSeq))
		return err
	}
	if err := s.convs.CommitSummary(ctx, claim, summary, estimateTokens(summary), target.Model); err != nil {
		_ = s.convs.ReleaseSummary(ctx, conversationID, int64(claim.BatchToSeq))
		return err
	}
	return nil
}
