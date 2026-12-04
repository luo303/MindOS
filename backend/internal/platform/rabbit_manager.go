package platform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"
)

const rabbitRetryMax = 15 * time.Second

type rabbitLink interface {
	PublishEnvelope(context.Context, Envelope) error
	ConsumeEnvelopes(context.Context, func(context.Context, Envelope) error) error
	watchClose() (<-chan *amqp.Error, <-chan *amqp.Error)
	abort()
}

type rabbitSession struct {
	link    rabbitLink
	invalid chan struct{}
	once    sync.Once
}

func (session *rabbitSession) invalidate() {
	session.once.Do(func() { close(session.invalid) })
}

// RabbitManager owns one replaceable connection shared by the publisher and workers.
type RabbitManager struct {
	current        atomic.Pointer[rabbitSession]
	open           func(context.Context) (rabbitLink, error)
	log            *zap.Logger
	retryMin       time.Duration
	publishTimeout time.Duration
}

func NewRabbitManager(opts RabbitOptions, log *zap.Logger) *RabbitManager {
	if log == nil {
		log = zap.NewNop()
	}
	return &RabbitManager{
		open: func(ctx context.Context) (rabbitLink, error) { return OpenRabbit(ctx, opts, log) },
		log:  log, retryMin: time.Second, publishTimeout: publishConfirmTimeout,
	}
}

func (manager *RabbitManager) PublishEnvelope(ctx context.Context, env Envelope) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	session := manager.current.Load()
	if session == nil {
		return ErrQueueClosed
	}
	select {
	case <-session.invalid:
		return ErrQueueClosed
	default:
	}

	publishCtx, cancel := context.WithTimeout(ctx, manager.publishTimeout)
	defer cancel()
	stop := context.AfterFunc(publishCtx, session.invalidate)
	err := session.link.PublishEnvelope(publishCtx, env)
	stop()
	if publishCtx.Err() != nil {
		session.invalidate()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var networkErr net.Error
	if publishCtx.Err() != nil || errors.Is(err, ErrQueueClosed) || errors.As(err, &networkErr) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) {
		session.invalidate()
		return fmt.Errorf("%w: publish outcome unknown", ErrQueueClosed)
	}
	return err
}

// Run retries from cold start and replaces failed sessions until ctx is canceled.
// Call it once per manager.
func (manager *RabbitManager) Run(ctx context.Context, workers int, handle func(context.Context, Envelope) error) {
	delay := manager.retryMin
	for ctx.Err() == nil {
		link, err := manager.open(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			manager.log.Warn("rabbitmq connection setup failed", zap.Duration("retry_in", delay))
		} else {
			manager.serve(ctx, link, workers, handle)
			delay = manager.retryMin
		}
		if !waitRabbitRetry(ctx, delay) {
			return
		}
		delay = min(delay*2, rabbitRetryMax)
	}
}

func (manager *RabbitManager) serve(ctx context.Context, link rabbitLink, workers int, handle func(context.Context, Envelope) error) {
	connectionClosed, publishingClosed := link.watchClose()
	session := &rabbitSession{link: link, invalid: make(chan struct{})}
	workerCtx, cancelWorkers := context.WithCancel(ctx)
	manager.current.Store(session)
	manager.log.Info("rabbitmq publishing ready; subscribing consumers")
	handleDelivery := func(subscriptionCtx context.Context, envelope Envelope) error {
		if err := subscriptionCtx.Err(); err != nil {
			return err
		}
		return handle(ctx, envelope)
	}
	var running sync.WaitGroup
	for range workers {
		running.Go(func() { manager.consume(workerCtx, link, handleDelivery) })
	}

	select {
	case <-ctx.Done():
	case <-connectionClosed:
	case <-publishingClosed:
	case <-session.invalid:
	}
	session.invalidate()
	manager.current.Store(nil)
	cancelWorkers()
	link.abort()
	running.Wait()
	if ctx.Err() == nil {
		manager.log.Warn("rabbitmq session lost; reconnecting")
	}
}

func (manager *RabbitManager) consume(ctx context.Context, link rabbitLink, handle func(context.Context, Envelope) error) {
	for ctx.Err() == nil {
		err := link.ConsumeEnvelopes(ctx, handle)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			manager.log.Warn("rabbitmq consumer stopped; resubscribing", zap.Error(err))
		}
		if !waitRabbitRetry(ctx, manager.retryMin) {
			return
		}
	}
}

func waitRabbitRetry(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}
