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
	rabbit, err := OpenRabbit(RabbitOptions{URL: url, Queue: queue, Prefetch: 1}, nil)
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
