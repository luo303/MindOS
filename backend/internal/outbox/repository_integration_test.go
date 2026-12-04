package outbox

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/luo303/mindos/backend/internal/migrate"
	"github.com/luo303/mindos/backend/internal/platform"
	"github.com/luo303/mindos/backend/internal/testsupport"
	"github.com/luo303/mindos/backend/migrations"
)

type integrationRabbitPublisher struct{ rabbit *platform.Rabbit }

func (publisher integrationRabbitPublisher) Publish(ctx context.Context, msg Message) error {
	payload, err := json.Marshal(msg.Payload)
	if err != nil {
		return err
	}
	return publisher.rabbit.PublishEnvelope(ctx, platform.Envelope{MessageID: msg.MessageID, Topic: msg.Topic, Payload: payload})
}

func TestOutboxDoesNotMarkReturnedPublicationSentIntegration(t *testing.T) {
	broker := os.Getenv("MINDOS_TEST_RABBIT_URL")
	if broker == "" {
		t.Skip("MINDOS_TEST_RABBIT_URL not set")
	}
	ctx := t.Context()
	sqlDB := testsupport.NewDatabase(t, "outbox_return")
	if err := migrate.New(sqlDB, migrations.FS).Up(ctx); err != nil {
		t.Fatal(err)
	}
	database := testsupport.NewGorm(t, sqlDB)
	repository := NewRepository(database)
	message := New("fixture.returned", "1", nil)
	if err := repository.Append(ctx, message); err != nil {
		t.Fatal(err)
	}
	admin, err := amqp.Dial(broker)
	if err != nil {
		t.Fatal("dial test RabbitMQ failed")
	}
	defer admin.Close()
	channel, err := admin.Channel()
	if err != nil {
		t.Fatal(err)
	}
	defer channel.Close()
	queue := "mindos-test-return-" + uuid.NewString()
	rabbit, err := platform.OpenRabbit(ctx, platform.RabbitOptions{URL: broker, Queue: queue}, nil)
	if err != nil {
		t.Fatal("open isolated RabbitMQ queue failed")
	}
	defer rabbit.Close()
	if _, err := channel.QueueDelete(queue, false, false, false); err != nil {
		t.Fatal(err)
	}
	relay := NewRelay(repository, integrationRabbitPublisher{rabbit: rabbit}, nil, RelayOptions{})
	if sent, err := relay.Drain(ctx); err != nil || sent != 0 {
		t.Fatalf("relay counted returned message as sent: count=%d err=%v", sent, err)
	}
	var current Message
	if err := database.First(&current, message.ID).Error; err != nil {
		t.Fatal(err)
	}
	if current.Status != StatusPending || current.PublishedAt != nil || current.PublishAttempts != 1 || current.Attempts != 0 {
		t.Fatalf("unexpected result after return: status=%d attempts=%d publish_attempts=%d published_at=%v", current.Status, current.Attempts, current.PublishAttempts, current.PublishedAt)
	}
}

func TestOutboxPersistsIndependentRetryCountersIntegration(t *testing.T) {
	ctx := t.Context()
	sqlDB := testsupport.NewDatabase(t, "outbox_attempts")
	if err := migrate.New(sqlDB, migrations.FS).Up(ctx); err != nil {
		t.Fatal(err)
	}
	db := testsupport.NewGorm(t, sqlDB)
	repo := NewRepository(db)
	msg := New("fixture", "1", nil)
	if err := repo.Append(ctx, msg); err != nil {
		t.Fatal(err)
	}
	check := func(execution, publish int, status Status) {
		t.Helper()
		var current Message
		if err := db.First(&current, msg.ID).Error; err != nil {
			t.Fatal(err)
		}
		if current.Attempts != execution || current.PublishAttempts != publish || current.Status != status {
			t.Fatalf("execution=%d publish=%d status=%d; expected %d/%d/%d", current.Attempts, current.PublishAttempts, current.Status, execution, publish, status)
		}
	}
	if err := repo.Reschedule(ctx, *msg, time.Second, "test publish failure"); err != nil {
		t.Fatal(err)
	}
	check(0, 1, StatusPending)
	msg.PublishAttempts = 1
	if err := repo.MarkSent(ctx, *msg); err != nil {
		t.Fatal(err)
	}
	if err := repo.RescheduleByMessageID(ctx, msg.MessageID, 0, time.Second, "test execution failure"); err != nil {
		t.Fatal(err)
	}
	check(1, 1, StatusPending)
	if err := repo.MarkSent(ctx, *msg); err != nil {
		t.Fatal(err)
	}
	check(1, 1, StatusPending)
	if err := repo.GiveUp(ctx, *msg, "late failure"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Reschedule(ctx, *msg, time.Second, "late retry"); err != nil {
		t.Fatal(err)
	}
	check(1, 1, StatusPending)
	msg.Attempts = 1
	if err := repo.GiveUp(ctx, *msg, "test final publish failure"); err != nil {
		t.Fatal(err)
	}
	check(1, 2, StatusFailed)
}
