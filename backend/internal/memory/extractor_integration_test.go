package memory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luo303/mindos/backend/internal/chatmodel"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
)

type batchTestSources map[int64]Source

func (sources batchTestSources) ReadMemoryTurn(_ context.Context, _, _, messageID, _ int64) (Source, error) {
	return sources[messageID], nil
}

func TestMemoryBatchRetriesInvalidModelOutputIntegration(t *testing.T) {
	service, db, owner, _ := setupMemory(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var conversation, message, answer int64
	const text = "以后代码示例默认用 Rust"
	const value = "默认使用 Rust 编写代码示例"
	proposal := map[string]any{"action": "create", "category": "preference", "scope": "", "value": value, "certainty": "explicit", "evidence": text}
	var requests atomic.Int32
	var sourceID atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil || len(payload.Messages) != 2 {
			t.Errorf("unexpected extraction request: messages=%d, err=%v", len(payload.Messages), err)
		} else {
			var input struct{ Turns []map[string]any }
			if err := json.Unmarshal([]byte(payload.Messages[1].Content), &input); err != nil || len(input.Turns) != 1 {
				t.Errorf("unexpected extraction input: turns=%d, err=%v", len(input.Turns), err)
			} else if turn := input.Turns[0]; turn["user"] != text || len(turn) != 3 {
				t.Error("expected only user text, source ID and timestamp in the extraction turn")
			}
		}
		var items []any
		if requests.Add(1) == 1 {
			items = []any{proposal}
		} else {
			items = []any{map[string]any{"source_id": sourceID.Load(), "memory": proposal}}
		}
		content, _ := json.Marshal(items)
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": string(content)}, "finish_reason": "stop"}},
		})
	}))
	defer provider.Close()
	models := chatmodel.NewService(chatmodel.NewRepository(db), nil, nil)
	model, err := models.Create(ctx, owner, chatmodel.CreateInput{Name: "fixture", Model: "fixture", BaseURL: provider.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw("INSERT INTO conversations (owner_id) VALUES (?) RETURNING id", owner).Scan(&conversation).Error; err != nil {
			return err
		}
		if err := tx.Raw("INSERT INTO messages (owner_id, conversation_id, role, seq, content) VALUES (?, ?, 'user', 1, ?) RETURNING id", owner, conversation, text).Scan(&message).Error; err != nil {
			return err
		}
		if err := RegisterTurnTx(tx, owner, conversation, message, model.ID, 1); err != nil {
			return err
		}
		if err := tx.Raw("INSERT INTO messages (owner_id, conversation_id, role, seq, content) VALUES (?, ?, 'assistant', 2, '收到') RETURNING id", owner, conversation).Scan(&answer).Error; err != nil {
			return err
		}
		if err := FinishTurnTx(tx, owner, conversation, message, answer); err != nil {
			return err
		}
		return tx.Exec("UPDATE memory_schedule SET due_at = now() WHERE owner_id = ? AND conversation_id = ?", owner, conversation).Error
	}); err != nil {
		t.Fatal(err)
	}
	if queued, err := service.repo.enqueueBatch(ctx); err != nil || !queued {
		t.Fatalf("enqueue = %v, %v", queued, err)
	}
	sourceID.Store(message)
	var payload []byte
	var event BatchEvent
	if err := db.Raw("SELECT payload FROM outbox WHERE topic = ? AND msg_key = ?", BatchTopic, strconv.FormatInt(conversation, 10)).Row().Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, &event); err != nil {
		t.Fatal(err)
	}
	core, observed := observer.New(zap.InfoLevel)
	extractor := NewExtractor(batchTestSources{message: {Content: text, CreatedAt: time.Now().UTC()}}, models, service, zap.New(core))
	if err := extractor.RunBatch(ctx, event, "fixture-delivery", 1); err == nil {
		t.Fatal("invalid model response was acknowledged as a successful batch")
	}
	if extracted, err := service.repo.extracted(ctx, ExtractEvent{OwnerID: owner, MessageID: message}); err != nil || extracted {
		t.Fatalf("invalid model response recorded a receipt: %v, %v", extracted, err)
	}
	if err := extractor.RunBatch(ctx, event, "fixture-delivery", 2); err != nil {
		t.Fatalf("retry valid response: %v", err)
	}
	failed, done := observed.FilterMessage("memory batch failed").All(), observed.FilterMessage("memory batch finished").All()
	if len(failed) != 1 || len(done) != 1 {
		t.Fatalf("failure logs = %d, completion logs = %d", len(failed), len(done))
	}
	failure, success := failed[0].ContextMap(), done[0].ContextMap()
	if failure["reason"] != "invalid_schema" || failure["message_id"] != "fixture-delivery" || failure["attempt"] != int64(1) ||
		success["attempt"] != int64(2) || success["conversation_id"] != conversation || success["generation"] != event.Generation ||
		success["model_config_id"] != model.ID || success["saved_memories"] != int64(1) || success["pending_candidates"] != int64(0) {
		t.Fatalf("unexpected batch diagnostics: %+v / %+v", failure, success)
	}
	if items, err := service.List(ctx, owner); err != nil || len(items) != 1 || items[0].Value != value {
		t.Fatalf("saved memories: %+v, %v", items, err)
	}
	if profile, err := service.Context(ctx, owner); err != nil || !strings.Contains(profile, value) {
		t.Fatalf("cross-conversation context: %q, %v", profile, err)
	}
}
