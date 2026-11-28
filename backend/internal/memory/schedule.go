package memory

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/luo303/mindos/backend/internal/outbox"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// BatchTopic 复用可靠投递；空闲计时在 PG 调度表，不在 RabbitMQ。
const BatchTopic = "memory.extract_batch"

// BatchEvent 只含租户和可失效的调度代次，正文在消费时重新读取。
type BatchEvent struct {
	OwnerID        int64 `json:"owner_id"`
	ConversationID int64 `json:"conversation_id"`
	Generation     int64 `json:"generation"`
}

const memoryHardDueSQL = `EXISTS (SELECT 1 FROM memory_turns completed
	WHERE completed.owner_id = s.owner_id AND completed.conversation_id = s.conversation_id
	AND completed.answer_id IS NOT NULL AND completed.finished_at <= now() - interval '20 minutes')`

const memoryReadySQL = `((s.due_at <= now()
	AND NOT EXISTS (SELECT 1 FROM memory_turns t WHERE t.owner_id = s.owner_id AND t.conversation_id = s.conversation_id AND t.answer_id IS NULL AND t.started_at > now() - interval '1 day'))
	OR ` + memoryHardDueSQL + `)`

// RegisterTurnTx 伴随用户消息落库；生成中的轮次会挡住尚未开始的提炼。
func RegisterTurnTx(tx *gorm.DB, owner, conversation, message, model int64, seq int) error {
	if err := lockSettings(tx, owner); err != nil {
		return err
	}
	settings, err := readSettings(tx, owner, conversation)
	if err != nil || settings.Mode == "off" || settings.ConversationOff {
		return err
	}
	if err := tx.Exec(`INSERT INTO memory_schedule AS s(owner_id, conversation_id, due_at)
	VALUES (?, ?, now() + interval '5 minutes') ON CONFLICT(owner_id, conversation_id) DO UPDATE SET
	due_at = excluded.due_at, attempts = 0,
	generation = CASE WHEN s.running OR `+memoryHardDueSQL+` THEN s.generation ELSE s.generation + 1 END,
	lease_until = CASE WHEN s.running OR `+memoryHardDueSQL+` THEN s.lease_until ELSE NULL END`, owner, conversation).Error; err != nil {
		return err
	}
	return tx.Exec(`INSERT INTO memory_turns(owner_id, conversation_id, message_id, model_id, message_seq) VALUES (?, ?, ?, ?, ?)`, owner, conversation, message, model, seq).Error
}

// FinishTurnTx 伴随最终回答落库。失败只解除生成占位，不拿来提炼。
func FinishTurnTx(tx *gorm.DB, owner, conversation, message, answer int64) error {
	if err := tx.Exec(`UPDATE memory_schedule s SET due_at = now() + interval '5 minutes'
		WHERE s.owner_id = ? AND s.conversation_id = ? AND EXISTS (
			SELECT 1 FROM memory_turns t WHERE t.owner_id = s.owner_id AND t.conversation_id = s.conversation_id AND t.message_id = ? AND t.answer_id IS NULL)`, owner, conversation, message).Error; err != nil {
		return err
	}
	if answer == 0 {
		return tx.Exec(`DELETE FROM memory_turns WHERE owner_id = ? AND conversation_id = ? AND message_id = ? AND answer_id IS NULL`, owner, conversation, message).Error
	}
	return tx.Exec(`UPDATE memory_turns SET answer_id = ?, finished_at = now() WHERE owner_id = ? AND conversation_id = ? AND message_id = ? AND answer_id IS NULL`, answer, owner, conversation, message).Error
}

func (repo *Repository) enqueueBatch(ctx context.Context) (bool, error) {
	var queued bool
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var event BatchEvent
		// 锁只覆盖认领和 outbox 插入。相邻实例跳过已锁行，不在事务里调模型。
		row := tx.Raw(`SELECT s.owner_id, s.conversation_id, s.generation FROM memory_schedule s
			WHERE ` + memoryReadySQL + ` AND s.attempts < 4 AND (s.lease_until IS NULL OR s.lease_until <= now())
			AND EXISTS (SELECT 1 FROM memory_turns t WHERE t.owner_id = s.owner_id AND t.conversation_id = s.conversation_id AND t.answer_id IS NOT NULL)
			ORDER BY s.due_at, s.owner_id, s.conversation_id LIMIT 1 FOR UPDATE OF s SKIP LOCKED`).Scan(&event)
		if row.Error != nil || row.RowsAffected == 0 {
			return row.Error
		}
		event.Generation++
		if err := tx.Exec(`UPDATE memory_schedule s SET generation = ?, running = false, attempts = attempts + 1,
			lease_until = now() + interval '15 minutes', through_seq = (
			SELECT max(message_seq) FROM (SELECT message_seq FROM memory_turns WHERE owner_id = ? AND conversation_id = ? AND answer_id IS NOT NULL ORDER BY message_seq LIMIT s.batch_limit) batch)
			WHERE owner_id = ? AND conversation_id = ?`, event.Generation, event.OwnerID, event.ConversationID, event.OwnerID, event.ConversationID).Error; err != nil {
			return err
		}
		queued = true
		return outbox.AppendTx(ctx, tx, outbox.New(BatchTopic, strconv.FormatInt(event.ConversationID, 10), map[string]any{
			"owner_id": event.OwnerID, "conversation_id": event.ConversationID, "generation": event.Generation,
		}))
	})
	return queued && err == nil, err
}

// RunScheduler 扫描持久化的截止时间；重启不会靠重建进程内定时器。
func (service *Service) RunScheduler(ctx context.Context, log *zap.Logger) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Error("memory scheduler panicked")
		}
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for range 16 {
				pollCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
				queued, err := service.repo.enqueueBatch(pollCtx)
				cancel()
				if err != nil && !errors.Is(err, context.Canceled) {
					log.Warn("schedule memory batch", zap.Error(err))
				}
				if !queued {
					break
				}
			}
		}
	}
}

func (event BatchEvent) validate() error {
	if event.OwnerID <= 0 || event.ConversationID <= 0 || event.Generation <= 0 {
		return fmt.Errorf("invalid memory batch ids")
	}
	return nil
}
