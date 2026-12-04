package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/chat"
	"github.com/luo303/mindos/backend/internal/config"
	"github.com/luo303/mindos/backend/internal/dispatch"
	"github.com/luo303/mindos/backend/internal/knowledge"
	"github.com/luo303/mindos/backend/internal/memory"
	"github.com/luo303/mindos/backend/internal/outbox"
	"github.com/luo303/mindos/backend/internal/platform"
	"github.com/luo303/mindos/backend/internal/reaper"
	"github.com/luo303/mindos/backend/internal/task"
)

func startWorkers(
	ctx context.Context, cfg *config.Config, db *gorm.DB, rabbit *platform.RabbitManager,
	authRepo *auth.Repository, taskRepo *task.Repository, knowledgeSvc *knowledge.Service,
	chats chatServices, indexes searchIndexes, log *zap.Logger,
) func() {
	// —— 异步链路：outbox → RabbitMQ → 消费者 ——
	//
	// 三段各管一件事：relay 把表里的待发消息送出去，consumer 收到消息后干活
	// 并更新 tasks，补扫负责收拾"消息丢了"的残局。
	outboxRepo := outbox.NewRepository(db)

	consumer := dispatch.NewConsumer(dispatch.NewSQLStore(outboxRepo), log.Named("dispatch"), dispatch.DefaultMaxAttempts)
	for _, kind := range []string{knowledge.KindDocumentImport, knowledge.KindDocumentReindex, knowledge.KindDocumentEmbed} {
		consumer.Register(kind, documentTaskHandler(kind, knowledgeSvc, taskRepo, dispatch.DefaultMaxAttempts, log))
	}

	registerSearchHandlers(consumer, indexes.documents, chats.messageIndexer)
	consumer.Register(chat.SummaryTopic, func(ctx context.Context, env platform.Envelope) error {
		var payload struct {
			ConversationID int64 `json:"conversation_id"`
			OwnerID        int64 `json:"owner_id"`
		}
		if err := json.Unmarshal(env.Payload, &payload); err != nil {
			return fmt.Errorf("decode summary payload: %w", err)
		}
		if payload.ConversationID <= 0 || payload.OwnerID <= 0 {
			return fmt.Errorf("summary payload has invalid ids: %+v", payload)
		}
		return chats.chat.SummarizeConversation(ctx, payload.OwnerID, payload.ConversationID)
	})
	consumer.Register(memory.ExtractTopic, func(context.Context, platform.Envelope) error { return nil })
	consumer.Register(memory.IndexSyncTopic, func(ctx context.Context, env platform.Envelope) error {
		if indexes.memories == nil {
			return nil
		}
		return chats.memories.SyncIndex(ctx, indexes.memories, env)
	})
	consumer.Register(memory.BatchTopic, memoryExtractHandler(memory.NewExtractor(chats.chat, chats.models, chats.memories, log.Named("memory-extract"))))

	relay := outbox.NewRelay(outboxRepo, relayPublisher{rabbit: rabbit}, log.Named("relay"), outbox.RelayOptions{})

	// 兜底：broker 只管"送到"，管不了"消费端半路崩了"。
	// 卡在 running 的任务队列里已经没有任何消息，只有对账能把它捞回来。
	reaper := reaper.New(db, taskRepo, outboxRepo, authRepo, log.Named("reaper"), reaper.Options{
		Interval:   cfg.Reaper.Interval,
		StaleAfter: cfg.Reaper.StaleAfter,
		Retention:  cfg.Reaper.Retention,
	})

	asyncCtx, stopAsync := context.WithCancel(ctx)
	var asyncWG sync.WaitGroup
	asyncWG.Add(1)
	go func() { defer asyncWG.Done(); relay.Run(asyncCtx) }()
	if indexes.documents != nil {
		asyncWG.Add(1)
		go func() { defer asyncWG.Done(); indexes.documents.RunReconciliation(asyncCtx) }()
	}
	asyncWG.Add(1)
	go func() { defer asyncWG.Done(); reaper.Run(asyncCtx) }()
	asyncWG.Add(1)
	go func() { defer asyncWG.Done(); chats.memories.RunScheduler(asyncCtx, log.Named("memory-scheduler")) }()
	asyncWG.Add(1)
	go func() { defer asyncWG.Done(); chats.memories.RunVectorIndexer(asyncCtx, log.Named("memory-index")) }()
	asyncWG.Go(func() { rabbit.Run(asyncCtx, cfg.Job.Workers, consumer.Handle) })
	// 退出时取消后台任务，等待消费者和连接管理器收尾，再释放数据库。
	return func() {
		stopAsync()
		done := make(chan struct{})
		go func() { asyncWG.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(cfg.App.ShutdownTimeout):
			log.Warn("async workers did not stop before shutdown timeout",
				zap.Duration("timeout", cfg.App.ShutdownTimeout))
		}
	}
}

func registerSearchHandlers(consumer *dispatch.Consumer, searchIndexer *knowledge.SearchIndexer, messageIndexer *chat.MessageIndexer) {
	// 检索索引事件：ES 未启用时注册空处理器，避免 outbox 里的 search.*
	// 被当成未知 topic 丢弃并刷错误日志。
	decodeDocumentID := func(env platform.Envelope) (int64, error) {
		var payload struct {
			DocumentID int64 `json:"document_id"`
		}
		if err := json.Unmarshal(env.Payload, &payload); err != nil {
			return 0, fmt.Errorf("decode %s payload: %w", env.Topic, err)
		}
		if payload.DocumentID <= 0 {
			return 0, fmt.Errorf("%s payload has invalid document_id %d", env.Topic, payload.DocumentID)
		}
		return payload.DocumentID, nil
	}
	searchUpsert := func(ctx context.Context, env platform.Envelope) error {
		if searchIndexer == nil {
			return nil
		}
		id, err := decodeDocumentID(env)
		if err != nil {
			return err
		}
		return searchIndexer.UpsertDocument(ctx, id)
	}
	searchDelete := func(ctx context.Context, env platform.Envelope) error {
		if searchIndexer == nil {
			return nil
		}
		id, err := decodeDocumentID(env)
		if err != nil {
			return err
		}
		return searchIndexer.DeleteDocument(ctx, id)
	}
	consumer.Register(knowledge.SearchTopicDocumentUpsert, searchUpsert)
	consumer.Register(knowledge.SearchTopicDocumentDelete, searchDelete)

	decodeMessageID := func(env platform.Envelope) (int64, error) {
		var payload struct {
			MessageID int64 `json:"message_id"`
		}
		if err := json.Unmarshal(env.Payload, &payload); err != nil {
			return 0, fmt.Errorf("decode %s payload: %w", env.Topic, err)
		}
		if payload.MessageID <= 0 {
			return 0, fmt.Errorf("%s payload has invalid message_id %d", env.Topic, payload.MessageID)
		}
		return payload.MessageID, nil
	}
	messageUpsert := func(ctx context.Context, env platform.Envelope) error {
		if messageIndexer == nil {
			return nil
		}
		id, err := decodeMessageID(env)
		if err != nil {
			return err
		}
		return messageIndexer.Upsert(ctx, id)
	}
	messageEmbed := func(ctx context.Context, env platform.Envelope) error {
		if messageIndexer == nil {
			return nil
		}
		id, err := decodeMessageID(env)
		if err != nil {
			return err
		}
		return messageIndexer.Embed(ctx, id)
	}
	messageDelete := func(ctx context.Context, env platform.Envelope) error {
		if messageIndexer == nil {
			return nil
		}
		id, err := decodeMessageID(env)
		if err != nil {
			return err
		}
		return messageIndexer.Delete(ctx, id)
	}
	consumer.Register(chat.SearchMessageUpsert, messageUpsert)
	consumer.Register(chat.SearchMessageEmbed, messageEmbed)
	consumer.Register(chat.SearchMessageDelete, messageDelete)
	consumer.Register(chat.SearchConversationDelete, func(ctx context.Context, env platform.Envelope) error {
		if messageIndexer == nil {
			return nil
		}
		var payload struct {
			ConversationID int64 `json:"conversation_id"`
			OwnerID        int64 `json:"owner_id"`
		}
		if err := json.Unmarshal(env.Payload, &payload); err != nil {
			return fmt.Errorf("decode conversation delete payload: %w", err)
		}
		if payload.ConversationID <= 0 || payload.OwnerID <= 0 {
			return fmt.Errorf("conversation delete payload has invalid ids: %+v", payload)
		}
		return messageIndexer.DeleteConversation(ctx, payload.OwnerID, payload.ConversationID)
	})
}

// relayPublisher 把 platform.RabbitManager 适配成 outbox.Queue。
//
// 适配放在启动装配层：两边都不该认识对方的类型，
// 装配层是唯一合理的位置。
type relayPublisher struct{ rabbit *platform.RabbitManager }

func (p relayPublisher) Publish(ctx context.Context, m outbox.Message) error {
	payload, err := json.Marshal(map[string]any(m.Payload))
	if err != nil {
		return fmt.Errorf("marshal outbox payload: %w", err)
	}
	err = p.rabbit.PublishEnvelope(ctx, platform.Envelope{
		MessageID: m.MessageID,
		Topic:     m.Topic,
		MsgKey:    m.MsgKey,
		Payload:   payload,
		Attempt:   m.Attempts,
	})
	if errors.Is(err, platform.ErrQueueClosed) {
		return fmt.Errorf("%w: %v", outbox.ErrQueueUnavailable, err)
	}
	return err
}
