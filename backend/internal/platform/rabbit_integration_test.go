package platform

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRabbitConfirmedPublishAndRedeliveryIntegration(t *testing.T) {
	url := os.Getenv("MINDOS_TEST_RABBIT_URL")
	if url == "" {
		t.Skip("MINDOS_TEST_RABBIT_URL not set")
	}
	queue := "mindos-test-confirm-" + uuid.NewString()
	rabbit, err := OpenRabbit(t.Context(), RabbitOptions{URL: url, Queue: queue, Prefetch: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer rabbit.Close()
	admin, err := rabbit.conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	deleted := false
	defer func() {
		if !deleted {
			_, _ = admin.QueueDelete(queue, false, false, false)
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	env := Envelope{MessageID: uuid.NewString(), Topic: "test.confirm"}
	if err := rabbit.PublishEnvelope(ctx, env); err != nil {
		t.Fatal(err)
	}
	storeErr := errors.New("durable store offline")
	if err := rabbit.ConsumeEnvelopes(ctx, func(_ context.Context, got Envelope) error {
		if got.MessageID != env.MessageID {
			t.Fatalf("unexpected message %q", got.MessageID)
		}
		return storeErr
	}); !errors.Is(err, storeErr) {
		t.Fatalf("first delivery error = %v", err)
	}
	consumed := false
	if err := rabbit.ConsumeEnvelopes(ctx, func(_ context.Context, got Envelope) error {
		consumed = got.MessageID == env.MessageID
		cancel()
		return nil
	}); err != nil || !consumed {
		t.Fatalf("expected redelivery, consumed=%v error=%v", consumed, err)
	}
	if _, err := admin.QueueDelete(queue, false, false, false); err != nil {
		t.Fatal(err)
	}
	deleted = true
	confirmCtx, cancelPublish := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancelPublish()
	if err := rabbit.PublishEnvelope(confirmCtx, env); !errors.Is(err, errUnroutable) {
		t.Fatalf("mandatory publication error = %v, want unroutable", err)
	}
}

func TestRabbitManagerResubscribesAfterTransportLossIntegration(t *testing.T) {
	url := os.Getenv("MINDOS_TEST_RABBIT_URL")
	if url == "" {
		t.Skip("MINDOS_TEST_RABBIT_URL not set")
	}
	queue := "mindos-test-reconnect-" + uuid.NewString()
	opts := RabbitOptions{URL: url, Queue: queue, Prefetch: 1}
	admin, err := OpenRabbit(t.Context(), opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.channel.QueueDelete(queue, false, false, false)
		_ = admin.Close()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	done := make(chan struct{})
	delivered := make(chan Envelope, 2)
	manager := NewRabbitManager(opts, nil)
	go func() {
		defer close(done)
		manager.Run(ctx, 1, func(_ context.Context, env Envelope) error {
			delivered <- env
			return nil
		})
	}()
	t.Cleanup(func() { cancel(); waitRabbitSignal(t, done) })

	var previousID string
	publishAndReceive := func(previous *rabbitSession) *rabbitSession {
		t.Helper()
		env := Envelope{MessageID: uuid.NewString(), Topic: "test.reconnect"}
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			if current := manager.current.Load(); current != nil && current != previous {
				if err := manager.PublishEnvelope(ctx, env); err != nil {
					t.Fatal(err)
				}
				for {
					select {
					case got := <-delivered:
						if got.MessageID == previousID {
							continue
						}
						if got.MessageID != env.MessageID {
							t.Fatalf("delivery ID = %q; want %q", got.MessageID, env.MessageID)
						}
						previousID = env.MessageID
						return current
					case <-ctx.Done():
						t.Fatal("consumer did not receive publication")
					}
				}
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				t.Fatal("manager did not establish a new session")
			}
		}
	}
	first := publishAndReceive(nil)
	if err := first.link.(*Rabbit).transport.Close(); err != nil {
		t.Fatal(err)
	}
	publishAndReceive(first)
}
