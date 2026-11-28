package memory

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/luo303/mindos/backend/internal/chatmodel"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// 执行租约晚于请求与前后数据库操作的总预算，避免正常调用被调度器当成失联。
const batchRunLease = extractionTimeout + 30*time.Second

type batchTurn struct {
	MessageID int64     `json:"source_id"`
	AnswerID  int64     `json:"-"`
	ModelID   int64     `json:"-"`
	UserText  string    `json:"user"`
	Answer    string    `json:"assistant_context"`
	CreatedAt time.Time `json:"time_utc"`
}

func decodeBatchProposals(turns []batchTurn, raw string) (map[int64][]openProposal, int, error) {
	if len(raw) > 12000 || !json.Valid([]byte(raw)) || !strings.HasPrefix(strings.TrimSpace(raw), "[") {
		return nil, 0, batchError("validate_output", "invalid_json_array", nil)
	}
	var fields []struct {
		SourceID int64           `json:"source_id"`
		Memory   json.RawMessage `json:"memory"`
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&fields) != nil || len(fields) > 3 {
		return nil, len(fields), batchError("validate_output", "invalid_schema", nil)
	}
	result := make(map[int64][]openProposal)
	for _, field := range fields {
		for _, turn := range turns {
			if turn.MessageID == field.SourceID {
				if proposals := decodeProposals(turn.UserText, "["+string(field.Memory)+"]"); len(proposals) > 0 {
					result[field.SourceID] = append(result[field.SourceID], proposals...)
				}
				break
			}
		}
	}
	if len(fields) > 0 && len(result) == 0 {
		return nil, len(fields), batchError("validate_output", "no_valid_source_or_content", nil)
	}
	return result, len(fields), nil
}

func (repo *Repository) startBatch(ctx context.Context, event BatchEvent) ([]batchTurn, error) {
	var turns []batchTurn
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		claim := tx.Exec(`UPDATE memory_schedule s SET running = true, lease_until = now() + CAST(? AS integer) * interval '1 second'
			WHERE s.owner_id = ? AND s.conversation_id = ? AND s.generation = ? AND NOT s.running
			AND s.lease_until IS NOT NULL AND s.due_at <= now()
			AND NOT EXISTS (SELECT 1 FROM memory_turns t WHERE t.owner_id = s.owner_id AND t.conversation_id = s.conversation_id AND t.answer_id IS NULL AND t.started_at > now() - interval '1 day')`, int(batchRunLease/time.Second), event.OwnerID, event.ConversationID, event.Generation)
		if claim.Error != nil || claim.RowsAffected == 0 {
			return claim.Error
		}
		return tx.Raw(`SELECT t.message_id, t.answer_id, t.model_id FROM memory_turns t
			JOIN memory_schedule s ON s.owner_id = t.owner_id AND s.conversation_id = t.conversation_id
			WHERE t.owner_id = ? AND t.conversation_id = ? AND t.answer_id IS NOT NULL AND t.message_seq <= s.through_seq
			ORDER BY t.message_seq`, event.OwnerID, event.ConversationID).Scan(&turns).Error
	})
	return turns, err
}

func (repo *Repository) releaseBatch(ctx context.Context, event BatchEvent) error {
	return repo.db.WithContext(ctx).Exec(`UPDATE memory_schedule SET running = false, lease_until = now() + interval '15 minutes'
		WHERE owner_id = ? AND conversation_id = ? AND generation = ? AND running`, event.OwnerID, event.ConversationID, event.Generation).Error
}

func (repo *Repository) commitBatch(ctx context.Context, event BatchEvent, turns []batchTurn, proposals map[int64][]openProposal, related []Memory, duplicates map[string]bool) (batchWrites, error) {
	var writes batchWrites
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockSettings(tx, event.OwnerID); err != nil {
			return err
		}
		settings, err := readSettings(tx, event.OwnerID, event.ConversationID)
		if err != nil || settings.Mode == "off" || settings.ConversationOff {
			return err
		}
		var through int
		row := tx.Raw(`SELECT through_seq FROM memory_schedule WHERE owner_id = ? AND conversation_id = ? AND generation = ? AND running FOR UPDATE`, event.OwnerID, event.ConversationID, event.Generation).Scan(&through)
		if row.Error != nil || row.RowsAffected == 0 {
			return row.Error
		}
		for _, turn := range turns {
			if turn.CreatedAt.IsZero() {
				continue
			}
			source := ExtractEvent{OwnerID: event.OwnerID, ConversationID: event.ConversationID, MessageID: turn.MessageID}
			if err := storeProposalsTx(tx, source, turn.CreatedAt, proposals[turn.MessageID], related, duplicates, settings, &writes); err != nil {
				return err
			}
		}
		if err := tx.Exec(`DELETE FROM memory_turns WHERE owner_id = ? AND conversation_id = ? AND message_seq <= ? AND answer_id IS NOT NULL`, event.OwnerID, event.ConversationID, through).Error; err != nil {
			return err
		}
		writes.committed = true
		return tx.Exec(`UPDATE memory_schedule s SET running = false, lease_until = NULL, attempts = 0,
			due_at = CASE WHEN EXISTS (SELECT 1 FROM memory_turns t WHERE t.owner_id = s.owner_id AND t.conversation_id = s.conversation_id AND t.answer_id IS NOT NULL)
			THEN s.due_at ELSE 'infinity'::timestamptz END
			WHERE s.owner_id = ? AND s.conversation_id = ?`, event.OwnerID, event.ConversationID).Error
	})
	// 事务失败时已计数的写入也被回滚，不报告它们已经生效。
	if err != nil {
		return batchWrites{}, err
	}
	return writes, nil
}

// RunBatch 只在租约认领后读取一批，模型调用在事务外；失败交给现有投递重试。
// messageID 来自 outbox 信封，attempt 按本次执行从 1 开始计数。
func (extractor *Extractor) RunBatch(ctx context.Context, event BatchEvent, messageID string, attempt int) (resultErr error) {
	start := time.Now()
	trace := batchDiagnostic{log: extractor.log.With(zap.String("message_id", messageID), zap.Int64("owner_id", event.OwnerID),
		zap.Int64("conversation_id", event.ConversationID), zap.Int64("generation", event.Generation), zap.Int("attempt", attempt)), outcome: "failed"}
	defer func() { trace.finish(time.Since(start), resultErr) }()
	if err := event.validate(); err != nil {
		return batchError("read_event", "invalid_event", err)
	}
	select {
	case extractor.parallel <- struct{}{}:
		defer func() { <-extractor.parallel }()
	default:
		return batchError("acquire_slot", "worker_busy", nil)
	}
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	settings, err := extractor.preferences.Settings(readCtx, event.OwnerID, event.ConversationID)
	if err != nil {
		return batchError("read_settings", "read_failed", err)
	}
	if settings.Mode == "off" || settings.ConversationOff {
		trace.outcome = "disabled"
		return nil
	}
	repo := extractor.preferences.repo
	turns, err := repo.startBatch(readCtx, event)
	if err != nil {
		return batchError("claim_batch", "claim_failed", err)
	}
	trace.turns = len(turns)
	if len(turns) == 0 {
		trace.outcome = "not_claimed_or_empty"
		return nil
	}
	defer func() {
		if resultErr != nil {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			if err := repo.releaseBatch(releaseCtx, event); err != nil {
				failure := batchError("release_batch", "release_failed", err)
				trace.log.Warn("memory batch release failed", zap.Error(failure))
				resultErr = errors.Join(resultErr, failure)
			}
		}
	}()
	var eligible []batchTurn
	var queries []string
	for index, turn := range turns {
		source, err := extractor.sources.ReadMemoryTurn(readCtx, event.OwnerID, event.ConversationID, turn.MessageID, turn.AnswerID)
		if err != nil {
			return batchError("read_turns", "read_failed", err)
		}
		if source.Content == "" || !safeContent(source.Content) {
			continue
		}
		turn.UserText, turn.CreatedAt = clipped(source.Content, 2000), source.CreatedAt
		if safeContent(source.Answer) {
			turn.Answer = clipped(source.Answer, 600)
		}
		turns[index] = turn
		eligible = append(eligible, turn)
		queries = append(queries, turn.UserText)
	}
	var proposals map[int64][]openProposal
	var related []Memory
	var duplicates map[string]bool
	trace.eligible = len(eligible)
	if len(eligible) > 0 {
		trace.modelID = eligible[len(eligible)-1].ModelID
		target, err := extractor.models.Resolve(readCtx, event.OwnerID, &trace.modelID)
		if err != nil {
			if errors.Is(err, chatmodel.ErrNotFound) || errors.Is(err, chatmodel.ErrNotConfigured) {
				return batchError("resolve_model", "model_config_missing", err)
			}
			return batchError("resolve_model", "resolve_failed", err)
		}
		searchCtx, cancelSearch := context.WithTimeout(ctx, 8*time.Second)
		groups, err := extractor.preferences.extractionMatches(searchCtx, event.OwnerID, queries)
		cancelSearch()
		if err != nil {
			return batchError("read_related", "read_failed", err)
		}
		related = extractionContext(groups, extractionRelatedLimit)
		trace.related = len(related)
		input, err := json.Marshal(map[string]any{"turns": eligible, "related_memories": related})
		if err != nil {
			return batchError("build_input", "encode_failed", err)
		}
		output, err := generateExtraction(ctx, target, batchExtractPrompt, string(input), &trace)
		if err != nil {
			return err
		}
		proposals, trace.proposed, err = decodeBatchProposals(eligible, output)
		if err != nil {
			return err
		}
		for _, items := range proposals {
			trace.valid += len(items)
		}
		if settings.Mode == "auto" {
			reviewCtx, cancelReview := context.WithTimeout(ctx, 8*time.Second)
			duplicates, err = extractor.preferences.reviewNewMemories(reviewCtx, event.OwnerID, eligible, proposals)
			cancelReview()
			if err != nil {
				return batchError("review_create", "read_failed", err)
			}
		}
	}
	writeCtx, cancelWrite := context.WithTimeout(ctx, 5*time.Second)
	defer cancelWrite()
	trace.writes, err = repo.commitBatch(writeCtx, event, turns, proposals, related, duplicates)
	if err != nil {
		return batchError("commit_batch", "write_failed", err)
	}
	switch {
	case !trace.writes.committed:
		trace.outcome = "commit_skipped"
	case trace.eligible == 0:
		trace.outcome = "no_eligible_turns"
	case trace.proposed == 0:
		trace.outcome = "no_proposals"
	default:
		trace.outcome = "processed"
	}
	return nil
}
