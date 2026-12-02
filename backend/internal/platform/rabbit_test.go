package platform

import (
	"context"
	"errors"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

type testPublishConfirmation bool

func (confirmation testPublishConfirmation) WaitContext(ctx context.Context) (bool, error) {
	return bool(confirmation), ctx.Err()
}

type silentPublishConfirmation struct{}

func (silentPublishConfirmation) WaitContext(ctx context.Context) (bool, error) {
	<-ctx.Done()
	return false, ctx.Err()
}

func TestPublisherConfirmationTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := waitPublication(ctx, silentPublishConfirmation{}, make(chan amqp.Return, 1), "current"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("confirmation error = %v, want deadline exceeded", err)
	}
}

func TestPublisherConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ack      bool
		returned []string
		closed   bool
		cancel   bool
		want     error
	}{
		{name: "ack", ack: true},
		{name: "late return for another attempt", ack: true, returned: []string{"old"}},
		{name: "return followed by ack", ack: true, returned: []string{"old", "current"}, want: errUnroutable},
		{name: "nack", want: errPublishNack},
		{name: "closed channel", closed: true, want: ErrQueueClosed},
		{name: "canceled", cancel: true, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			returns := make(chan amqp.Return, len(tc.returned))
			for _, id := range tc.returned {
				returns <- amqp.Return{CorrelationId: id}
			}
			if tc.closed {
				close(returns)
			}
			if err := waitPublication(ctx, testPublishConfirmation(tc.ack), returns, "current"); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}
