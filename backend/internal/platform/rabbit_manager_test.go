package platform

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"
)

type fakeRabbitLink struct {
	connClosed, pubClosed chan *amqp.Error
	subscribed            chan struct{}
	aborted               chan struct{}
	publish               func(context.Context, Envelope) error
	consume               func(context.Context, func(context.Context, Envelope) error) error
}

func newFakeRabbitLink() *fakeRabbitLink {
	return &fakeRabbitLink{
		connClosed: make(chan *amqp.Error), pubClosed: make(chan *amqp.Error),
		subscribed: make(chan struct{}, 4), aborted: make(chan struct{}),
	}
}

func (link *fakeRabbitLink) PublishEnvelope(ctx context.Context, env Envelope) error {
	if link.publish == nil {
		return nil
	}
	return link.publish(ctx, env)
}

func (link *fakeRabbitLink) ConsumeEnvelopes(ctx context.Context, handle func(context.Context, Envelope) error) error {
	link.subscribed <- struct{}{}
	if link.consume != nil {
		return link.consume(ctx, handle)
	}
	<-ctx.Done()
	return ctx.Err()
}

func (link *fakeRabbitLink) watchClose() (<-chan *amqp.Error, <-chan *amqp.Error) {
	return link.connClosed, link.pubClosed
}

func (link *fakeRabbitLink) abort() { close(link.aborted) }

func waitRabbitSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for RabbitMQ test signal")
	}
}

func startTestRabbitManager(t *testing.T, manager *RabbitManager) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); waitRabbitSignal(t, done) })
	go func() {
		defer close(done)
		manager.Run(ctx, 1, nil)
	}()
}

func TestRabbitManagerRecoversStartupAndRuntimeFailures(t *testing.T) {
	first, second, third := newFakeRabbitLink(), newFakeRabbitLink(), newFakeRabbitLink()
	manager := NewRabbitManager(RabbitOptions{}, zap.NewNop())
	manager.retryMin = time.Millisecond
	var dials atomic.Int32
	manager.open = func(ctx context.Context) (rabbitLink, error) {
		switch dials.Add(1) {
		case 1:
			return nil, errors.New("broker not ready")
		case 2:
			return first, nil
		case 3:
			return second, nil
		case 4:
			return third, nil
		default:
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}
	if err := manager.PublishEnvelope(t.Context(), Envelope{}); !errors.Is(err, ErrQueueClosed) {
		t.Fatalf("offline publish = %v", err)
	}
	startTestRabbitManager(t, manager)
	waitRabbitSignal(t, first.subscribed)
	close(first.connClosed)
	waitRabbitSignal(t, first.aborted)
	waitRabbitSignal(t, second.subscribed)
	close(second.pubClosed)
	waitRabbitSignal(t, second.aborted)
	waitRabbitSignal(t, third.subscribed)
	if err := manager.PublishEnvelope(t.Context(), Envelope{MessageID: "recovered"}); err != nil {
		t.Fatalf("publish after reconnect: %v", err)
	}
}

func TestRabbitManagerReplacesTimedOutPublisherWithoutInvalidatingNewLink(t *testing.T) {
	first, second := newFakeRabbitLink(), newFakeRabbitLink()
	returnOld := make(chan struct{})
	first.publish = func(_ context.Context, _ Envelope) error {
		select {
		case <-returnOld:
		case <-t.Context().Done():
		}
		return ErrQueueClosed
	}
	manager := NewRabbitManager(RabbitOptions{}, nil)
	manager.publishTimeout = 50 * time.Millisecond
	manager.retryMin = time.Millisecond
	var dials atomic.Int32
	manager.open = func(ctx context.Context) (rabbitLink, error) {
		switch dials.Add(1) {
		case 1:
			return first, nil
		case 2:
			return second, nil
		default:
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}
	startTestRabbitManager(t, manager)
	waitRabbitSignal(t, first.subscribed)
	result := make(chan error, 1)
	go func() { result <- manager.PublishEnvelope(t.Context(), Envelope{MessageID: "same-id"}) }()
	waitRabbitSignal(t, first.aborted)
	waitRabbitSignal(t, second.subscribed)
	close(returnOld)
	if err := <-result; !errors.Is(err, ErrQueueClosed) {
		t.Fatalf("uncertain publication = %v", err)
	}
	if err := manager.PublishEnvelope(t.Context(), Envelope{MessageID: "same-id"}); err != nil {
		t.Fatalf("late old error stopped new link: %v", err)
	}
}

func TestRabbitManagerKeepsSessionAfterConsumerAndMessageErrors(t *testing.T) {
	link := newFakeRabbitLink()
	link.publish = func(context.Context, Envelope) error { return errUnroutable }
	var subscriptions atomic.Int32
	link.consume = func(ctx context.Context, _ func(context.Context, Envelope) error) error {
		if subscriptions.Add(1) == 1 {
			return errors.New("delivery not settled")
		}
		<-ctx.Done()
		return ctx.Err()
	}
	manager := NewRabbitManager(RabbitOptions{}, nil)
	manager.retryMin = time.Millisecond
	var dials atomic.Int32
	manager.open = func(ctx context.Context) (rabbitLink, error) {
		if dials.Add(1) == 1 {
			return link, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	startTestRabbitManager(t, manager)
	waitRabbitSignal(t, link.subscribed)
	if err := manager.PublishEnvelope(t.Context(), Envelope{}); !errors.Is(err, errUnroutable) {
		t.Fatalf("unroutable message = %v", err)
	}
	waitRabbitSignal(t, link.subscribed)
	if got := dials.Load(); got != 1 {
		t.Fatalf("unexpected reconnect, dials=%d", got)
	}
}

func TestRabbitManagerDisconnectLetsCurrentDeliverySettle(t *testing.T) {
	link := newFakeRabbitLink()
	link.consume = func(ctx context.Context, handle func(context.Context, Envelope) error) error {
		return handle(ctx, Envelope{})
	}
	manager := NewRabbitManager(RabbitOptions{}, nil)
	var dials atomic.Int32
	manager.open = func(ctx context.Context) (rabbitLink, error) {
		if dials.Add(1) == 1 {
			return link, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	handling := make(chan struct{})
	settled := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		manager.Run(ctx, 1, func(deliveryCtx context.Context, _ Envelope) error {
			close(handling)
			select {
			case <-link.aborted:
			case <-deliveryCtx.Done():
			}
			err := deliveryCtx.Err()
			settled <- err
			return err
		})
	}()
	t.Cleanup(func() { cancel(); waitRabbitSignal(t, done) })
	waitRabbitSignal(t, handling)
	close(link.connClosed)
	select {
	case err := <-settled:
		if err != nil {
			t.Fatalf("lost broker canceled the in-flight business handler: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("delivery did not settle after disconnect")
	}
}

func TestRabbitManagerCallerCancelUnblocksPublishWrite(t *testing.T) {
	link := newFakeRabbitLink()
	publishing := make(chan struct{})
	link.publish = func(context.Context, Envelope) error {
		close(publishing)
		select {
		case <-link.aborted:
		case <-t.Context().Done():
		}
		return ErrQueueClosed
	}
	manager := NewRabbitManager(RabbitOptions{}, nil)
	var dials atomic.Int32
	manager.open = func(ctx context.Context) (rabbitLink, error) {
		if dials.Add(1) == 1 {
			return link, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	startTestRabbitManager(t, manager)
	waitRabbitSignal(t, link.subscribed)
	publishCtx, cancelPublish := context.WithCancel(t.Context())
	defer cancelPublish()
	result := make(chan error, 1)
	go func() { result <- manager.PublishEnvelope(publishCtx, Envelope{}) }()
	waitRabbitSignal(t, publishing)
	cancelPublish()
	waitRabbitSignal(t, link.aborted)
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled blocked publish = %v", err)
	}
}

func TestRabbitManagerStopsDuringDial(t *testing.T) {
	manager := NewRabbitManager(RabbitOptions{}, nil)
	dialing := make(chan struct{})
	manager.open = func(ctx context.Context) (rabbitLink, error) {
		close(dialing)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		manager.Run(ctx, 1, nil)
	}()
	waitRabbitSignal(t, dialing)
	cancel()
	waitRabbitSignal(t, done)
}

func TestOpenRabbitStopsDuringHandshake(t *testing.T) {
	config := net.ListenConfig{}
	listener, err := config.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		link, err := openRabbit(ctx, RabbitOptions{URL: "amqp://" + listener.Addr().String()}, nil)
		if link != nil {
			link.abort()
		}
		done <- err
	}()
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	socket, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("handshake unexpectedly succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled handshake kept the socket open")
	}
}
