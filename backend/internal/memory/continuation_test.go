package memory

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luo303/mindos/backend/internal/chatmodel"
)

func TestExtractionWindowKeepsUnprocessedText(t *testing.T) {
	text := strings.Repeat("甲", 2000) + "。最后还有一条事实"
	first, next := extractionWindow(text, 0, 2000)
	if len([]rune(first)) != 2000 || next <= 0 || next > 2000 {
		t.Fatalf("first window = %d runes, continuation = %d", len([]rune(first)), next)
	}
	last, end := extractionWindow(text, next, 2000)
	if !strings.HasSuffix(last, "最后还有一条事实") || end != 0 {
		t.Fatalf("finishing window missed tail: next=%d end=%d", next, end)
	}
}

func TestMemoryContinuationHandlesTenFactsWhileConversationIsBusyIntegration(t *testing.T) {
	service, db, owner, _ := setupMemory(t)
	ctx := t.Context()
	facts := strings.Fields("Aster Birch Cedar Dahlia Elm Fir Ginkgo Holly Iris Juniper")
	var lines []string
	for _, fact := range facts {
		lines = append(lines, "My ongoing project is "+fact+".")
	}
	text := strings.Join(lines, "\n")
	provider := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		var input struct{ Turns []batchTurn }
		if json.NewDecoder(request.Body).Decode(&body) != nil || len(body.Messages) != 2 || json.Unmarshal([]byte(body.Messages[1].Content), &input) != nil || len(input.Turns) != 1 {
			http.Error(writer, "bad extraction input", http.StatusBadRequest)
			return
		}
		turn := input.Turns[0]
		proposals := make([]any, 0)
		for index, line := range lines {
			if strings.Contains(turn.UserText, line) && len(proposals) < extractionProposalLimit {
				proposals = append(proposals, map[string]any{"source_id": turn.MessageID, "memory": map[string]any{
					"action": "create", "category": "project", "value": facts[index], "certainty": "explicit", "evidence": line,
				}})
			}
		}
		content, _ := json.Marshal(proposals)
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"choices": []any{map[string]any{
			"message": map[string]any{"role": "assistant", "content": string(content)}, "finish_reason": "stop",
		}}})
	}))
	defer provider.Close()
	models := chatmodel.NewService(chatmodel.NewRepository(db), nil, nil)
	model, err := models.Create(ctx, owner, chatmodel.CreateInput{Name: "fixture", Model: "fixture", BaseURL: provider.URL})
	if err != nil {
		t.Fatal(err)
	}
	var conversation, message, answer, pendingMessage int64
	if err := db.Raw(`INSERT INTO conversations(owner_id) VALUES (?) RETURNING id`, owner).Scan(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	insert := func(seq int, role, content string, dest *int64) {
		t.Helper()
		if err := db.Raw(`INSERT INTO messages(owner_id, conversation_id, seq, role, content) VALUES (?, ?, ?, ?, ?) RETURNING id`, owner, conversation, seq, role, content).Scan(dest).Error; err != nil {
			t.Fatal(err)
		}
	}
	insert(1, "user", text, &message)
	insert(2, "assistant", "收到", &answer)
	insert(3, "user", "仍在生成的轮次", &pendingMessage)
	for _, err := range []error{RegisterTurnTx(db, owner, conversation, message, model.ID, 1), FinishTurnTx(db, owner, conversation, message, answer), RegisterTurnTx(db, owner, conversation, pendingMessage, model.ID, 3)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if queued, err := service.repo.enqueueBatch(ctx); err != nil || queued {
		t.Fatalf("debounce started too early: %v, %v", queued, err)
	}
	if err := db.Exec(`UPDATE memory_turns SET finished_at = now() - interval '21 minutes' WHERE owner_id = ? AND message_id = ?`, owner, message).Error; err != nil {
		t.Fatal(err)
	}
	source := ExtractEvent{OwnerID: owner, MessageID: message, ConversationID: conversation}
	extractor := NewExtractor(batchTestSources{message: {Content: text, Answer: "收到", CreatedAt: time.Now()}}, models, service, nil)
	for index := range 10 {
		if queued, err := service.repo.enqueueBatch(ctx); err != nil || !queued {
			t.Fatalf("enqueue continuation %d: %v, %v", index, queued, err)
		}
		var generation int64
		if err := db.Raw(`SELECT generation FROM memory_schedule WHERE owner_id = ? AND conversation_id = ?`, owner, conversation).Scan(&generation).Error; err != nil {
			t.Fatal(err)
		}
		if err := extractor.RunBatch(ctx, BatchEvent{OwnerID: owner, ConversationID: conversation, Generation: generation}, "fixture", 1); err != nil {
			t.Fatal(err)
		}
		finished, err := service.repo.extracted(ctx, source)
		if err != nil || (index == 0 && finished) {
			t.Fatalf("overflow wrote receipt too early: %v, %v", finished, err)
		}
		if finished {
			break
		}
	}
	items, err := service.List(ctx, owner)
	if err != nil || len(items) != len(facts) {
		t.Fatalf("stored %d of %d facts: %v", len(items), len(facts), err)
	}
	var remaining int64
	if err := db.Raw(`SELECT message_id FROM memory_turns WHERE owner_id = ? AND conversation_id = ?`, owner, conversation).Scan(&remaining).Error; err != nil || remaining != pendingMessage {
		t.Fatalf("unexpected remaining turn: %d, %v", remaining, err)
	}
}
