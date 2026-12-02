package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"github.com/luo303/mindos/backend/internal/dispatch"
	"github.com/luo303/mindos/backend/internal/knowledge"
	"github.com/luo303/mindos/backend/internal/platform"
)

type documentProcessor interface {
	GetInternal(context.Context, int64) (*knowledge.Document, error)
	SettleCancelled(context.Context, int64, string) error
	ProcessImport(context.Context, int64) error
	ProcessEmbed(context.Context, int64) error
	ProcessReindex(context.Context, int64) error
	MarkEmbedFailed(context.Context, int64, error) error
	MarkProcessingFailed(context.Context, int64, error) error
}

type documentTaskStore interface {
	MarkRunning(context.Context, int64) (bool, error)
	MarkPending(context.Context, int64) error
	MarkSucceeded(context.Context, int64) error
	MarkCancelled(context.Context, int64) error
	MarkFailed(context.Context, int64, string, string) error
}

func documentTaskHandler(kind string, processor documentProcessor, tasks documentTaskStore, maxAttempts int, log *zap.Logger) dispatch.Handler {
	return func(ctx context.Context, env platform.Envelope) error {
		var payload struct {
			DocumentID int64 `json:"document_id"`
			TaskID     int64 `json:"task_id"`
		}
		if err := json.Unmarshal(env.Payload, &payload); err != nil {
			return fmt.Errorf("decode document task payload: %w", err)
		}
		if payload.DocumentID <= 0 || payload.TaskID <= 0 {
			return errors.New("invalid document task payload")
		}
		started, err := tasks.MarkRunning(ctx, payload.TaskID)
		if err != nil {
			return dispatch.RequireRedelivery(err)
		}
		if !started {
			return dispatch.ErrTaskAlreadyClaimed
		}

		settleCancelled := func() error {
			if err := processor.SettleCancelled(ctx, payload.DocumentID, kind); err != nil {
				return dispatch.RequireRedelivery(err)
			}
			return documentTaskWrite(tasks.MarkCancelled(ctx, payload.TaskID))
		}
		doc, err := processor.GetInternal(ctx, payload.DocumentID)
		if errors.Is(err, knowledge.ErrNotFound) {
			return documentTaskWrite(tasks.MarkFailed(ctx, payload.TaskID, knowledge.ErrorCode(err), err.Error()))
		}
		if err != nil {
			return dispatch.RequireRedelivery(err)
		}
		if doc.Status == knowledge.StatusCancelling {
			return settleCancelled()
		}

		var runErr error
		switch kind {
		case knowledge.KindDocumentEmbed:
			runErr = processor.ProcessEmbed(ctx, payload.DocumentID)
		case knowledge.KindDocumentReindex:
			runErr = processor.ProcessReindex(ctx, payload.DocumentID)
		default:
			runErr = processor.ProcessImport(ctx, payload.DocumentID)
		}
		if runErr == nil {
			latest, err := processor.GetInternal(ctx, payload.DocumentID)
			if err != nil && !errors.Is(err, knowledge.ErrNotFound) {
				return dispatch.RequireRedelivery(err)
			}
			if latest != nil && latest.Status == knowledge.StatusCancelling {
				return settleCancelled()
			}
			return documentTaskWrite(tasks.MarkSucceeded(ctx, payload.TaskID))
		}
		if errors.Is(runErr, knowledge.ErrStaleChunks) {
			log.Info("embedding result discarded, chunks were replaced", zap.Int64("document_id", payload.DocumentID))
			return documentTaskWrite(tasks.MarkSucceeded(ctx, payload.TaskID))
		}
		if knowledge.IsPermanent(runErr) || env.Attempt+1 >= maxAttempts {
			var writeErr error
			if kind == knowledge.KindDocumentEmbed {
				writeErr = processor.MarkEmbedFailed(ctx, payload.DocumentID, runErr)
			} else {
				writeErr = processor.MarkProcessingFailed(ctx, payload.DocumentID, runErr)
			}
			if writeErr != nil {
				return dispatch.RequireRedelivery(writeErr)
			}
			return documentTaskWrite(tasks.MarkFailed(ctx, payload.TaskID, knowledge.ErrorCode(runErr), runErr.Error()))
		}
		if err := tasks.MarkPending(ctx, payload.TaskID); err != nil {
			return dispatch.RequireRedelivery(err)
		}
		return runErr
	}
}

func documentTaskWrite(err error) error {
	if err != nil {
		return dispatch.RequireRedelivery(err)
	}
	return nil
}
