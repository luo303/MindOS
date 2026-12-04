package platform

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"
)

const rabbitSetupTimeout = 10 * time.Second

type RabbitOptions struct {
	URL      string
	Queue    string
	Prefetch int
}

// Rabbit 的发布和消费使用不同 channel，避免阻塞读取卡住发布。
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

func OpenRabbit(ctx context.Context, opts RabbitOptions, log *zap.Logger) (*Rabbit, error) {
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

	// 发布走默认交换机，路由键为队列名。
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
