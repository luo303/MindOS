// 本文件是 RabbitMQ 的最小封装：连接、声明队列、发布、消费。
//
// 发布确认只表示消息进入队列；业务结果和定时重试仍由 PostgreSQL 管理。
package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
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

const (
	publishConfirmTimeout = 5 * time.Second
	rabbitSetupTimeout    = 10 * time.Second
)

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

// Envelope 是 outbox 消息的完整信封。
//
// 与旧 TaskEnvelope 的区别：消息自带 message_id（消费端去重）、topic（路由）
// 与 msg_key（保序），消费端不再需要回表取这些元信息。
type Envelope struct {
	MessageID string          `json:"message_id"`
	Topic     string          `json:"topic"`
	MsgKey    string          `json:"msg_key"`
	Payload   json.RawMessage `json:"payload"`
	// Attempt 是执行重试计数（首次为零），由 relay 从 outbox.attempts 填入。
	// 放在信封上而不是 payload 里：它是消息元数据，业务参数不该被塞进重试计数。
	Attempt int `json:"attempt"`
}

// PublishEnvelope 投递一条 outbox 消息。
//
// 用 MessageId 作为 AMQP 层的消息 id：broker 侧可见，消费端也用同一个值去重，
// 排查"这条消息为什么被跳过"时不必两边对号。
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

// RabbitOptions 是连接与拓扑参数。
type RabbitOptions struct {
	URL      string
	Queue    string
	Prefetch int
}

// Rabbit 持有长连接与一条发布 channel。
//
// 为什么发布 channel 要单独一条：消费 channel 是阻塞读取的，共用一个 channel
// 会让发布和消费互相卡住（amqp091 的 channel 不是并发安全的）。
type Rabbit struct {
	conn            *amqp.Connection
	transport       net.Conn
	channel         *amqp.Channel
	opts            RabbitOptions
	log             *zap.Logger
	returns         <-chan amqp.Return
	pendingPublish  *amqp.DeferredConfirmation
	publishSequence uint64

	mu     sync.Mutex
	closed bool
}

// OpenRabbit 建立连接并声明队列。
//
// 队列声明成 durable：broker 重启后队列还在。消息用 Persistent 投递模式，
// 但**不依赖它保证不丢**——真正的保险是表里的 queued 行加补扫。
func OpenRabbit(opts RabbitOptions, log *zap.Logger) (*Rabbit, error) {
	return openRabbit(context.Background(), opts, log)
}

func openRabbit(ctx context.Context, opts RabbitOptions, log *zap.Logger) (*Rabbit, error) {
	if log == nil {
		log = zap.NewNop()
	}
	setupCtx, cancel := context.WithTimeout(ctx, rabbitSetupTimeout)
	defer cancel()
	var transport net.Conn
	var stopAbort func() bool
	opened := false
	defer func() {
		if stopAbort != nil {
			stopAbort()
		}
		if !opened && transport != nil {
			_ = transport.Close()
		}
	}()
	conn, err := amqp.DialConfig(opts.URL, amqp.Config{
		// 心跳必须开：NAT 或闲置连接会被中间设备静默丢弃，
		// 没有心跳时客户端要等到下一次 publish 才发现连接已死。
		Heartbeat: 10 * time.Second,
		Locale:    "en_US",
		Dial: func(network, address string) (net.Conn, error) {
			dialer := net.Dialer{}
			socket, err := dialer.DialContext(setupCtx, network, address)
			if err != nil {
				return nil, err
			}
			transport = socket
			stopAbort = context.AfterFunc(setupCtx, func() { _ = socket.Close() })
			return socket, nil
		},
	})
	if err != nil {
		return nil, fmt.Errorf("dial rabbitmq: %w", err)
	}

	ch, err := conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("open rabbitmq channel: %w", err)
	}

	// 直接投递到默认交换机（名字为空），routing key 就是队列名。
	// 一条队列不需要额外的 exchange：多一个交换机只是多一处要维护的路由规则。
	if _, err := ch.QueueDeclare(opts.Queue, true, false, false, false, nil); err != nil {
		return nil, fmt.Errorf("declare queue %q: %w", opts.Queue, err)
	}

	if err := ch.Confirm(false); err != nil {
		return nil, fmt.Errorf("enable rabbitmq publisher confirms: %w", err)
	}
	if !stopAbort() || setupCtx.Err() != nil {
		return nil, setupCtx.Err()
	}
	opened = true
	return &Rabbit{conn: conn, transport: transport, channel: ch, opts: opts, log: log, returns: ch.NotifyReturn(make(chan amqp.Return, 1))}, nil
}

func (rabbit *Rabbit) watchClose() (<-chan *amqp.Error, <-chan *amqp.Error) {
	return rabbit.conn.NotifyClose(make(chan *amqp.Error, 1)), rabbit.channel.NotifyClose(make(chan *amqp.Error, 1))
}

func (rabbit *Rabbit) abort() { _ = rabbit.transport.Close() }

// Healthy 报告连接是否还活着，供 /readyz 使用。
func (r *Rabbit) Healthy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.closed && r.conn != nil && !r.conn.IsClosed()
}

// Close 关闭 channel 与连接。可重复调用。
func (r *Rabbit) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	if r.channel != nil {
		_ = r.channel.Close()
	}
	if r.conn != nil {
		return r.conn.Close()
	}
	return nil
}
