package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"
)

// ErrQueueClosed 表示连接或 channel 已经关闭，调用方应当重建。
var ErrQueueClosed = errors.New("rabbitmq: connection closed")

var (
	errUnroutable  = errors.New("rabbitmq: publication unroutable")
	errPublishNack = errors.New("rabbitmq: publication negatively acknowledged")
)

const publishConfirmTimeout = 5 * time.Second

type publicationConfirmation interface {
	WaitContext(context.Context) (bool, error)
}

func waitPublication(ctx context.Context, confirmation publicationConfirmation, returns <-chan amqp.Return, attemptID string) error {
	acked, err := confirmation.WaitContext(ctx)
	if err != nil {
		return err
	}
	for {
		select {
		case returned, ok := <-returns:
			if !ok {
				return ErrQueueClosed
			}
			if returned.CorrelationId == attemptID {
				return errUnroutable
			}
		default:
			if acked {
				return nil
			}
			return errPublishNack
		}
	}
}

type Envelope struct {
	MessageID string          `json:"message_id"`
	Topic     string          `json:"topic"`
	MsgKey    string          `json:"msg_key"`
	Payload   json.RawMessage `json:"payload"`
	// 首次投递的 Attempt 为零。
	Attempt int `json:"attempt"`
}

func (r *Rabbit) PublishEnvelope(ctx context.Context, env Envelope) error {
	body, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("marshal envelope: %w", err)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.channel.IsClosed() {
		return ErrQueueClosed
	}
	if r.pendingPublish != nil {
		select {
		case <-r.pendingPublish.Done():
			select {
			case <-r.returns:
			default:
			}
			r.pendingPublish = nil
		default:
			return fmt.Errorf("%w: previous publication not resolved", ErrQueueClosed)
		}
	}
	r.publishSequence++
	attemptID := strconv.FormatUint(r.publishSequence, 10)
	confirmation, err := r.channel.PublishWithDeferredConfirmWithContext(ctx, "", r.opts.Queue, true, false, amqp.Publishing{
		ContentType:   "application/json",
		DeliveryMode:  amqp.Persistent,
		MessageId:     env.MessageID,
		CorrelationId: attemptID,
		Timestamp:     time.Now().UTC(),
		Body:          body,
	})
	if err != nil {
		// broker 重启会把 channel 关掉，但 closed 标志还是 false。
		// 把这类错误统一包成 ErrQueueClosed：上层据此判断"通道没了"，
		// 而不是当成"这条消息有问题"去消耗它的重试次数。
		if errors.Is(err, amqp.ErrClosed) {
			return fmt.Errorf("%w: %v", ErrQueueClosed, err)
		}
		return err
	}
	if confirmation == nil {
		return ErrQueueClosed
	}
	r.pendingPublish = confirmation
	confirmCtx, cancel := context.WithTimeout(ctx, publishConfirmTimeout)
	defer cancel()
	err = waitPublication(confirmCtx, confirmation, r.returns, attemptID)
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		r.pendingPublish = nil
	}
	if r.channel.IsClosed() {
		return ErrQueueClosed
	}
	return err
}

// ConsumeEnvelopes 阻塞消费信封格式的消息，直到 ctx 取消或连接断开。
//
// 只有处理函数确认结果或重试已持久化才 ACK；否则重新入队并结束本次订阅。
func (r *Rabbit) ConsumeEnvelopes(ctx context.Context, handle func(context.Context, Envelope) error) error {
	ch, err := r.conn.Channel()
	if err != nil {
		return fmt.Errorf("open consumer channel: %w", err)
	}
	defer func() { _ = ch.Close() }()

	if err := ch.Qos(r.opts.Prefetch, 0, false); err != nil {
		return fmt.Errorf("set qos: %w", err)
	}
	deliveries, err := ch.Consume(r.opts.Queue, "", false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consume %q: %w", r.opts.Queue, err)
	}

	r.log.Info("outbox consumer started",
		zap.String("queue", r.opts.Queue), zap.Int("prefetch", r.opts.Prefetch))

	for {
		select {
		case <-ctx.Done():
			return nil
		case d, ok := <-deliveries:
			if !ok {
				return ErrQueueClosed
			}
			if ctx.Err() != nil {
				return nil
			}
			var env Envelope
			if err := json.Unmarshal(d.Body, &env); err != nil || uuid.Validate(env.MessageID) != nil {
				r.log.Warn("dropping malformed envelope", zap.Int("body_len", len(d.Body)), zap.Error(err))
				_ = d.Reject(false)
				continue
			}
			if err := handle(ctx, env); err != nil {
				return errors.Join(fmt.Errorf("delivery not settled: %s/%s: %w", env.Topic, env.MessageID, err), d.Nack(false, true))
			}
			if err := d.Ack(false); err != nil {
				return fmt.Errorf("ack envelope %s: %w", env.MessageID, err)
			}
		}
	}
}
