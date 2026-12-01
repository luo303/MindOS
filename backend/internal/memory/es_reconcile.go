package memory

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"
)

// ReconcileReport summarizes a comparison starting from PostgreSQL facts.
type ReconcileReport struct {
	Checked, Missing, Behind, Ahead, Repaired, Failed int
}

type indexState struct {
	ID     string `json:"_id"`
	Found  bool
	Source memoryProjection `json:"_source"`
	Error  any
}

func (doc memoryProjection) documentID() string {
	return fmt.Sprintf("%d:%d", doc.OwnerID, doc.MemoryID)
}

func projectionDifference(state indexState, want memoryProjection) string {
	switch {
	case !state.Found:
		return "missing"
	case state.Source.Version > want.Version:
		return "ahead"
	case state.Source.Version < want.Version, state.Source.Status != want.Status,
		len(want.Embedding) != 0 && state.Source.ModelKey != want.ModelKey:
		return "behind"
	default:
		return ""
	}
}

func (index *Index) readStates(ctx context.Context, docs []memoryProjection) (map[string]indexState, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ids := make([]string, 0, len(docs))
	for _, doc := range docs {
		ids = append(ids, doc.documentID())
	}
	var response struct{ Docs []indexState }
	status, err := index.request(ctx, http.MethodPost, "/"+index.alias+"/_mget?realtime=false&_source_includes=version,status,model_key", map[string]any{"ids": ids}, &response)
	if err != nil {
		return nil, err
	}
	if status >= 300 || len(response.Docs) != len(ids) {
		return nil, fmt.Errorf("read memory index states: status %d, documents %d/%d", status, len(response.Docs), len(ids))
	}
	states := make(map[string]indexState, len(ids))
	for pos, doc := range response.Docs {
		if doc.Error != nil || doc.ID != ids[pos] {
			return nil, fmt.Errorf("read memory index state failed: id %s", ids[pos])
		}
		states[doc.ID] = doc
	}
	return states, nil
}

// ReconcileIndex compares PG with the configured index, optionally repairing gaps.
// Only the trusted maintenance command can request all owners by passing zero.
func (service *Service) ReconcileIndex(ctx context.Context, index *Index, owner int64, apply bool) (ReconcileReport, error) {
	var report ReconcileReport
	if owner < 0 || index == nil {
		return report, ErrInvalid
	}
	const pageSize = 100
	var after int64
	for {
		var rows []projectionRow
		query, args := projectionSelect+` WHERE m.id > ?`, []any{service.modelKey, after}
		if owner != 0 {
			query, args = query+` AND m.owner_id = ?`, append(args, owner)
		}
		readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := service.repo.db.WithContext(readCtx).Raw(query+` ORDER BY m.id LIMIT ?`, append(args, pageSize)...).Scan(&rows).Error
		cancel()
		if err != nil {
			return report, fmt.Errorf("read memory reconciliation page after id %d: %w", after, err)
		}
		if len(rows) == 0 {
			break
		}
		after = rows[len(rows)-1].ID
		docs := make([]memoryProjection, 0, len(rows))
		for _, row := range rows {
			doc, err := row.document(service.modelKey)
			if err != nil {
				return report, err
			}
			docs = append(docs, doc)
		}
		if err := index.reconcilePage(ctx, docs, apply, &report); err != nil {
			return report, err
		}
	}
	if report.Failed > 0 {
		return report, fmt.Errorf("memory index has %d unverified repairs", report.Failed)
	}
	if report.Ahead > 0 {
		return report, fmt.Errorf("memory index has %d versions ahead of the postgres snapshot; retry after writes settle, rebuild if they persist", report.Ahead)
	}
	return report, nil
}

func (index *Index) reconcilePage(ctx context.Context, docs []memoryProjection, apply bool, report *ReconcileReport) error {
	states, err := index.readStates(ctx, docs)
	if err != nil {
		return err
	}
	var repairs []memoryProjection
	for _, doc := range docs {
		report.Checked++
		switch projectionDifference(states[doc.documentID()], doc) {
		case "missing":
			report.Missing++
			repairs = append(repairs, doc)
		case "behind":
			report.Behind++
			repairs = append(repairs, doc)
		case "ahead":
			report.Ahead++
		}
	}
	if !apply || len(repairs) == 0 {
		return nil
	}
	// Limit concurrency so backfills do not overwhelm the live consumers.
	const workers = 8
	writeErrors := make([]error, len(repairs))
	var offset int
	for batch := range slices.Chunk(repairs, workers) {
		var group sync.WaitGroup
		for position, doc := range batch {
			group.Go(func() { writeErrors[offset+position] = index.upsert(ctx, doc) })
		}
		group.Wait()
		offset += len(batch)
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	states, err = index.readStates(ctx, repairs)
	if err != nil {
		report.Failed += len(repairs)
		return err
	}
	var firstUnverifiedError error
	for position, doc := range repairs {
		switch projectionDifference(states[doc.documentID()], doc) {
		case "":
			report.Repaired++
		case "ahead":
			report.Ahead++
		default:
			report.Failed++
			if firstUnverifiedError == nil {
				firstUnverifiedError = writeErrors[position]
			}
		}
	}
	if firstUnverifiedError != nil {
		return fmt.Errorf("verify memory index repair: %w", firstUnverifiedError)
	}
	return nil
}
