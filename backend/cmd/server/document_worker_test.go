package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/luo303/mindos/backend/internal/dispatch"
	"github.com/luo303/mindos/backend/internal/knowledge"
	"github.com/luo303/mindos/backend/internal/platform"
	"go.uber.org/zap"
)

type documentWorkerRepo struct {
	claimed   bool
	finishErr error
	status    string
}

func (repo *documentWorkerRepo) MarkRunning(context.Context, int64) (bool, error) {
	return repo.claimed, nil
}

func (repo *documentWorkerRepo) MarkPending(context.Context, int64) error {
	repo.status = "pending"
	return nil
}

func (repo *documentWorkerRepo) MarkSucceeded(context.Context, int64) error {
	repo.status = "succeeded"
	return repo.finishErr
}

func (repo *documentWorkerRepo) MarkCancelled(context.Context, int64) error {
	repo.status = "cancelled"
	return repo.finishErr
}

func (repo *documentWorkerRepo) MarkFailed(context.Context, int64, string, string) error {
	repo.status = "failed"
	return repo.finishErr
}

type documentWorkerReceipts struct{ receipts, retries int }

func (*documentWorkerReceipts) Consumed(context.Context, string) (bool, error) { return false, nil }

func (store *documentWorkerReceipts) MarkConsumed(context.Context, string, string) error {
	store.receipts++
	return nil
}

func (store *documentWorkerReceipts) Retry(context.Context, platform.Envelope, time.Duration, string) error {
	store.retries++
	return nil
}

func (store *documentWorkerReceipts) MarkFailed(context.Context, string, string, string) error {
	store.receipts++
	return nil
}

type documentWorkerService struct {
	documentProcessor
	status  string
	reads   int
	settles int
	workErr error
}

func (service *documentWorkerService) GetInternal(context.Context, int64) (*knowledge.Document, error) {
	service.reads++
	return &knowledge.Document{Status: service.status}, nil
}

func (service *documentWorkerService) ProcessImport(context.Context, int64) error {
	return service.workErr
}

func (service *documentWorkerService) SettleCancelled(context.Context, int64, string) error {
	service.settles++
	return nil
}

func (service *documentWorkerService) MarkProcessingFailed(context.Context, int64, error) error {
	return nil
}

func TestDocumentWorkerKeepsDeliveryOnTaskFinishFailure(t *testing.T) {
	storeErr := errors.New("task write unavailable")
	for _, test := range []struct {
		name    string
		status  string
		workErr error
		claimed bool
		want    string
		wantErr error
	}{
		{name: "success", status: knowledge.StatusReady, claimed: true, want: "succeeded", wantErr: storeErr},
		{name: "cancelled", status: knowledge.StatusCancelling, claimed: true, want: "cancelled", wantErr: storeErr},
		{name: "failed", status: knowledge.StatusReady, workErr: errors.New("processing failed"), claimed: true, want: "failed", wantErr: storeErr},
		{name: "duplicate does not settle another worker", status: knowledge.StatusCancelling},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := &documentWorkerRepo{claimed: test.claimed, finishErr: storeErr}
			service := &documentWorkerService{status: test.status, workErr: test.workErr}
			store := &documentWorkerReceipts{}
			consumer := dispatch.NewConsumer(store, nil, 1)
			consumer.Register(knowledge.KindDocumentImport, documentTaskHandler(knowledge.KindDocumentImport, service, repo, 1, zap.NewNop()))
			err := consumer.Handle(t.Context(), platform.Envelope{Topic: knowledge.KindDocumentImport, Payload: []byte(`{"document_id":1,"task_id":1}`)})
			if !errors.Is(err, test.wantErr) || repo.status != test.want || store.retries != 0 || store.receipts != 0 {
				t.Fatalf("result: err=%v status=%q retries=%d receipts=%d", err, repo.status, store.retries, store.receipts)
			}
			if !test.claimed && (service.reads != 0 || service.settles != 0) {
				t.Fatal("duplicate performed work without claiming task")
			}
		})
	}
}
