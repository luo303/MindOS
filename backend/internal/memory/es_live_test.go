package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/google/uuid"
	"github.com/luo303/mindos/backend/internal/dispatch"
	"github.com/luo303/mindos/backend/internal/outbox"
	"github.com/luo303/mindos/backend/internal/platform"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"
)

type liveMemoryPublisher struct{ rabbit *platform.Rabbit }

func (publisher liveMemoryPublisher) Publish(ctx context.Context, msg outbox.Message) error {
	payload, err := json.Marshal(msg.Payload)
	if err != nil {
		return err
	}
	return publisher.rabbit.PublishEnvelope(ctx, platform.Envelope{MessageID: msg.MessageID, Topic: msg.Topic, MsgKey: msg.MsgKey, Payload: payload, Attempt: msg.Attempts})
}

func deliverLiveMemoryEvent(t *testing.T, service *Service, index *Index, brokerURL string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	queue := "mindos-test-memory-" + uuid.NewString()
	rabbit, err := platform.OpenRabbit(ctx, platform.RabbitOptions{URL: brokerURL, Queue: queue, Prefetch: 1}, zap.NewNop())
	if err != nil {
		t.Fatalf("open isolated RabbitMQ queue failed")
	}
	t.Cleanup(func() {
		_ = rabbit.Close()
		connection, err := amqp.DialConfig(brokerURL, amqp.Config{Dial: amqp.DefaultDial(3 * time.Second)})
		if err != nil {
			t.Error("connect to RabbitMQ for isolated queue cleanup failed")
			return
		}
		defer connection.Close()
		channel, err := connection.Channel()
		if err != nil {
			t.Error("open RabbitMQ channel for isolated queue cleanup failed")
			return
		}
		defer channel.Close()
		if _, err := channel.QueueDelete(queue, false, false, false); err != nil {
			t.Error("remove isolated RabbitMQ queue failed")
		}
	})
	repo := outbox.NewRepository(service.repo.db)
	consumer := dispatch.NewConsumer(dispatch.NewSQLStore(repo), zap.NewNop(), dispatch.DefaultMaxAttempts)
	consumer.Register(IndexSyncTopic, func(ctx context.Context, env platform.Envelope) error { return service.SyncIndex(ctx, index, env) })
	relay := outbox.NewRelay(repo, liveMemoryPublisher{rabbit}, zap.NewNop(), outbox.RelayOptions{})
	if sent, err := relay.Drain(ctx); err != nil || sent != 1 {
		t.Fatalf("relay sent %d memory events: %v", sent, err)
	}
	handled := false
	var handleErr error
	err = rabbit.ConsumeEnvelopes(ctx, func(ctx context.Context, env platform.Envelope) error {
		handled, handleErr = true, consumer.Handle(ctx, env)
		cancel()
		return handleErr
	})
	if !handled || err != nil || handleErr != nil {
		t.Fatalf("live outbox delivery handled=%t consume=%v handler=%v", handled, err, handleErr)
	}
}

func liveMemoryIndex(t *testing.T) *Index {
	t.Helper()
	endpoint := os.Getenv("MINDOS_TEST_ES_URL")
	if endpoint == "" {
		t.Skip("set MINDOS_TEST_ES_URL to run the isolated Elasticsearch integration test")
	}
	client, err := elasticsearch.NewClient(elasticsearch.Config{Addresses: []string{endpoint}, DisableRetry: true,
		Username: os.Getenv("MINDOS_TEST_ES_USERNAME"), Password: os.Getenv("MINDOS_TEST_ES_PASSWORD")})
	if err != nil {
		t.Fatal(err)
	}
	index := NewIndex(client, "mindos-test-"+uuid.NewString())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		status, err := index.request(ctx, http.MethodDelete, "/"+index.alias+"-v1", nil, nil)
		if err != nil || status >= 300 && status != http.StatusNotFound {
			t.Errorf("remove isolated ES fixture: %d, %v", status, err)
		}
	})
	if err := index.Ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := index.Ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	return index
}

func TestMemoryESLiveProjectionRecallAndRepair(t *testing.T) {
	if os.Getenv("MINDOS_TEST_ES_URL") == "" {
		t.Skip("set MINDOS_TEST_ES_URL")
	}
	service, db, owner, other := setupMemory(t)
	index := liveMemoryIndex(t)
	ctx := t.Context()
	service.repo.WithIndexSync()
	var conversation int64
	if err := db.Raw("INSERT INTO conversations(owner_id) VALUES (?) RETURNING id", owner).Scan(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	const marker = "Orion 星河审批批次"
	item, err := service.CreateEntry(ctx, owner, marker, Metadata{Category: "project"})
	if err != nil {
		t.Fatal(err)
	}
	commitObserved := time.Now()
	var payload string
	if err := db.Raw("SELECT payload::text FROM outbox WHERE topic = ?", IndexSyncTopic).Row().Scan(&payload); err != nil {
		t.Fatal(err)
	}
	path := "direct handler, without broker"
	if broker := os.Getenv("MINDOS_TEST_RABBIT_URL"); broker != "" {
		deliverLiveMemoryEvent(t, service, index, broker)
		path = "Outbox relay and RabbitMQ"
	} else if err := service.SyncIndex(ctx, index, platform.Envelope{Payload: []byte(payload)}); err != nil {
		t.Fatal(err)
	}
	if got, err := index.search(ctx, owner, marker, "", nil, 24); err != nil || len(got) != 1 || got[0].ID != item.ID {
		t.Fatalf("initial BM25 = %+v, %v", got, err)
	}
	t.Logf("PG create return to BM25 visibility via %s: %s", path, time.Since(commitObserved).Round(time.Millisecond))
	foreign, err := service.CreateEntry(ctx, other, marker, Metadata{Category: "project"})
	if err != nil {
		t.Fatal(err)
	}
	if result, err := service.ReconcileIndex(ctx, index, 0, false); err != nil || result.Checked != 2 || result.Missing != 1 || result.Repaired != 0 {
		t.Fatalf("dry-run: %+v, %v", result, err)
	}
	if result, err := service.ReconcileIndex(ctx, index, 0, true); err != nil || result.Repaired != 1 {
		t.Fatalf("repair: %+v, %v", result, err)
	}
	if got, err := index.search(ctx, other, marker, "", nil, 24); err != nil || len(got) != 1 || got[0].ID != foreign.ID {
		t.Fatalf("other-owner BM25 = %+v, %v", got, err)
	}
	old := projectMemory(item, "", nil)
	service.WithEmbeddings(searchTestEmbedder{}, "fixed", "model1")
	if err := service.indexMemoryVectors(ctx); err != nil {
		t.Fatal(err)
	}
	if err := service.SyncIndex(ctx, index, platform.Envelope{Payload: []byte(payload)}); err != nil {
		t.Fatal(err)
	}
	if err := index.upsert(ctx, old); err != nil {
		t.Fatal(err)
	}
	vector := make([]float32, 1024)
	vector[0] = 1
	if got, err := index.search(ctx, owner, "", service.modelKey, vector, 24); err != nil || len(got) != 1 || got[0].ID != item.ID {
		t.Fatalf("real kNN = %+v, %v", got, err)
	}
	if got, err := index.search(ctx, owner, "", "other-model", vector, 24); err != nil || len(got) != 0 {
		t.Fatalf("wrong-model kNN = %+v, %v", got, err)
	}
	oldModel := service.modelKey
	service.WithEmbeddings(searchTestEmbedder{}, "fixed", "model2")
	if err := service.indexMemoryVectors(ctx); err != nil {
		t.Fatal(err)
	}
	if err := service.SyncIndex(ctx, index, platform.Envelope{Payload: []byte(payload)}); err != nil {
		t.Fatal(err)
	}
	if got, err := index.search(ctx, owner, "", oldModel, vector, 24); err != nil || len(got) != 0 {
		t.Fatalf("old model continued to match after replacement: %+v, %v", got, err)
	}
	for _, query := range []string{marker, "上次决定先做哪块"} {
		service.WithESRecall(nil, nil)
		native, err := service.SearchMemories(ctx, owner, conversation, query, 3)
		if err != nil {
			t.Fatal(err)
		}
		service.WithESRecall(index, nil)
		recalled, err := service.SearchMemories(ctx, owner, conversation, query, 3)
		if err != nil || len(recalled) != 1 || recalled[0].ID != item.ID {
			t.Fatalf("ES memory = %+v, %v", recalled, err)
		}
		t.Logf("synthetic fixture comparison (fake embedding): PG=%d ES=%d", len(native), len(recalled))
	}
	archivedItem, err := service.Update(ctx, owner, item.ID, item.Version, nil, "archived")
	if err != nil {
		t.Fatal(err)
	}
	if hits, err := service.SearchMemories(ctx, owner, conversation, marker, 3); err != nil || len(hits) != 0 {
		t.Fatalf("stale index leaked archived entry: %+v, %v", hits, err)
	}
	results := make(chan error, 2)
	go func() { results <- service.SyncIndex(ctx, index, platform.Envelope{Payload: []byte(payload)}) }()
	go func() { results <- index.upsert(ctx, projectMemory(item, service.modelKey, vector)) }()
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if got, err := index.search(ctx, owner, marker, "", nil, 24); err != nil || len(got) != 0 {
		t.Fatalf("older event resurrected archive: %+v, %v", got, err)
	}
	var stored struct {
		Source map[string]json.RawMessage `json:"_source"`
	}
	status, err := index.request(ctx, http.MethodGet, fmt.Sprintf("/%s/_doc/%s", index.alias, old.documentID()), nil, &stored)
	if err != nil || status != 200 || string(stored.Source["status"]) != `"archived"` || stored.Source["value"] != nil || stored.Source["embedding"] != nil || string(stored.Source["version"]) != fmt.Sprint(archivedItem.Version) {
		t.Fatalf("archive projection retained invalid fields: status %d, %v", status, err)
	}
}
