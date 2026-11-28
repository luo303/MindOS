package memory

import (
	"context"
	"fmt"
	"testing"

	"gorm.io/gorm"
)

func TestBatchEvidenceMustMatchSelectedUser(t *testing.T) {
	turns := []batchTurn{{MessageID: 7, UserText: "我用 Go"}, {MessageID: 9, UserText: "我用 Rust"}}
	got, proposed, err := decodeBatchProposals(turns, `[{"source_id":7,"memory":{"action":"create","category":"profile","value":"使用 Go","certainty":"explicit","evidence":"我用 Go"}},{"source_id":7,"memory":{"action":"create","category":"profile","value":"使用 Rust","certainty":"explicit","evidence":"我用 Rust"}}]`)
	if err != nil || proposed != 2 || len(got[7]) != 1 || len(got) != 1 {
		t.Fatalf("proposal count or evidence mismatch: proposed=%d accepted=%+v err=%v", proposed, got, err)
	}
}

func TestBatchProposalEmptyResultMustBeExplicit(t *testing.T) {
	turns := []batchTurn{{MessageID: 7, UserText: "只在这一次用 Python"}}
	if got, _, err := decodeBatchProposals(turns, `[]`); err != nil || len(got) != 0 {
		t.Fatalf("empty result = %+v, %v", got, err)
	}
	for _, response := range []string{`null`, `[{}]`, `[{"source_id":8,"memory":{"action":"create","category":"preference","value":"优先使用 Python","certainty":"explicit","evidence":"只在这一次用 Python"}}]`} {
		if _, _, err := decodeBatchProposals(turns, response); err == nil {
			t.Errorf("invalid response was treated as empty: %s", response)
		}
	}
}

func TestMemoryScheduleDebouncesPerConversationIntegration(t *testing.T) {
	service, db, owner, _ := setupMemory(t)
	ctx := context.Background()
	checkDeadline := func(tx *gorm.DB, conv int64) error {
		var matches bool
		if err := tx.Raw("SELECT due_at = now() + interval '5 minutes' FROM memory_schedule WHERE owner_id = ? AND conversation_id = ?", owner, conv).Scan(&matches).Error; err != nil {
			return err
		}
		if !matches {
			return fmt.Errorf("conversation %d deadline is not five minutes from now", conv)
		}
		return nil
	}
	newConversation := func() int64 {
		var conv int64
		if err := db.Raw("INSERT INTO conversations(owner_id) VALUES (?) RETURNING id", owner).Scan(&conv).Error; err != nil {
			t.Fatal(err)
		}
		return conv
	}
	start := func(conv int64, seq int) int64 {
		var message int64
		if err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Raw("INSERT INTO messages(owner_id, conversation_id, role, seq, content) VALUES (?, ?, 'user', ?, '我用 Go') RETURNING id", owner, conv, seq).Scan(&message).Error; err != nil {
				return err
			}
			if err := RegisterTurnTx(tx, owner, conv, message, 1, seq); err != nil {
				return err
			}
			return checkDeadline(tx, conv)
		}); err != nil {
			t.Fatal(err)
		}
		return message
	}
	finish := func(conv, message int64, seq int) {
		if err := db.Transaction(func(tx *gorm.DB) error {
			var answer int64
			if err := tx.Raw("INSERT INTO messages(owner_id, conversation_id, role, seq, content) VALUES (?, ?, 'assistant', ?, '收到') RETURNING id", owner, conv, seq).Scan(&answer).Error; err != nil {
				return err
			}
			if err := FinishTurnTx(tx, owner, conv, message, answer); err != nil {
				return err
			}
			return checkDeadline(tx, conv)
		}); err != nil {
			t.Fatal(err)
		}
	}
	due := func(conv int64) {
		if err := db.Exec("UPDATE memory_schedule SET due_at = now() WHERE owner_id = ? AND conversation_id = ?", owner, conv).Error; err != nil {
			t.Fatal(err)
		}
	}
	queue := func(want bool) {
		if queued, err := service.repo.enqueueBatch(ctx); err != nil || queued != want {
			t.Fatalf("queue = %v, %v; want %v", queued, err, want)
		}
	}
	generation := func(conv int64) BatchEvent {
		var gen int64
		if err := db.Raw("SELECT generation FROM memory_schedule WHERE owner_id = ? AND conversation_id = ?", owner, conv).Scan(&gen).Error; err != nil {
			t.Fatal(err)
		}
		return BatchEvent{OwnerID: owner, ConversationID: conv, Generation: gen}
	}
	first, second := newConversation(), newConversation()
	finish(first, start(first, 1), 2)
	start(second, 1)
	due(second)
	queue(false)
	due(first)
	queue(true)
	old := generation(first)
	next := start(first, 3)
	if turns, err := service.repo.startBatch(ctx, old); err != nil || len(turns) != 0 {
		t.Fatalf("stale event claimed turns: %+v %v", turns, err)
	}
	finish(first, next, 4)
	queue(false)
	due(first)
	queue(true)
	batch := generation(first)
	if err := db.Exec("UPDATE memory_schedule SET lease_until = now() - interval '1 minute' WHERE owner_id = ? AND conversation_id = ?", owner, first).Error; err != nil {
		t.Fatal(err)
	}
	turns, err := service.repo.startBatch(ctx, batch)
	if err != nil || len(turns) != 2 {
		t.Fatalf("late current generation must still claim the merged turns: %+v, %v", turns, err)
	}
	var leaseCoversCall bool
	if err := db.Raw("SELECT lease_until > now() + interval '75 seconds' FROM memory_schedule WHERE owner_id = ? AND conversation_id = ?", owner, first).Scan(&leaseCoversCall).Error; err != nil || !leaseCoversCall {
		t.Fatalf("running lease must cover the 60s request and database work: %v, %v", leaseCoversCall, err)
	}
	if duplicate, err := service.repo.startBatch(ctx, batch); err != nil || len(duplicate) != 0 {
		t.Fatalf("duplicate ran: %+v %v", duplicate, err)
	}
	if _, err := service.repo.commitBatch(ctx, batch, turns, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	queue(false)
	finish(second, start(second, 3), 4)
	if _, err := service.SetSettings(ctx, owner, 0, "off", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetSettings(ctx, owner, 0, "auto", nil); err != nil {
		t.Fatal(err)
	}
	due(second)
	queue(false)
}
