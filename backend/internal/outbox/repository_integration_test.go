package outbox

import (
	"testing"
	"time"

	"github.com/luo303/mindos/backend/internal/migrate"
	"github.com/luo303/mindos/backend/internal/testsupport"
	"github.com/luo303/mindos/backend/migrations"
)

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
	if err := repo.Reschedule(ctx, msg.ID, time.Second, "test publish failure"); err != nil {
		t.Fatal(err)
	}
	check(0, 1, StatusPending)
	if err := repo.MarkSent(ctx, msg.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.RescheduleByMessageID(ctx, msg.MessageID, time.Second, "test execution failure"); err != nil {
		t.Fatal(err)
	}
	check(1, 1, StatusPending)
	if err := repo.GiveUp(ctx, msg.ID, "test final publish failure"); err != nil {
		t.Fatal(err)
	}
	check(1, 2, StatusFailed)
}
