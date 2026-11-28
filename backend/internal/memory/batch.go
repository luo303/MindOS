package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

type batchTurn struct {
	MessageID int64     `json:"source_id"`
	AnswerID  int64     `json:"-"`
	ModelID   int64     `json:"-"`
	UserText  string    `json:"user"`
	Answer    string    `json:"assistant_context"`
	CreatedAt time.Time `json:"time_utc"`
}

func decodeBatchProposals(turns []batchTurn, raw string) (map[int64][]openProposal, error) {
	if len(raw) > 12000 || !json.Valid([]byte(raw)) || !strings.HasPrefix(strings.TrimSpace(raw), "[") {
		return nil, errors.New("memory batch response is not a bounded JSON array")
	}
	var fields []struct {
		SourceID int64           `json:"source_id"`
		Memory   json.RawMessage `json:"memory"`
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&fields) != nil || len(fields) > 3 {
		return nil, errors.New("memory batch response does not match the proposal schema")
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
		return nil, errors.New("memory batch response contains no valid sourced proposals")
	}
	return result, nil
}

func (repo *Repository) startBatch(ctx context.Context, event BatchEvent) ([]batchTurn, error) {
	var turns []batchTurn
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		claim := tx.Exec(`UPDATE memory_schedule s SET running = true, lease_until = now() + interval '1 minute'
			WHERE s.owner_id = ? AND s.conversation_id = ? AND s.generation = ? AND NOT s.running
			AND s.lease_until IS NOT NULL AND s.due_at <= now()
			AND NOT EXISTS (SELECT 1 FROM memory_turns t WHERE t.owner_id = s.owner_id AND t.conversation_id = s.conversation_id AND t.answer_id IS NULL AND t.started_at > now() - interval '1 day')`, event.OwnerID, event.ConversationID, event.Generation)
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

func (repo *Repository) commitBatch(ctx context.Context, event BatchEvent, turns []batchTurn, proposals map[int64][]openProposal, related []Memory) error {
	return repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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
			if err := storeProposalsTx(tx, source, turn.CreatedAt, proposals[turn.MessageID], related, settings); err != nil {
				return err
			}
		}
		if err := tx.Exec(`DELETE FROM memory_turns WHERE owner_id = ? AND conversation_id = ? AND message_seq <= ? AND answer_id IS NOT NULL`, event.OwnerID, event.ConversationID, through).Error; err != nil {
			return err
		}
		return tx.Exec(`UPDATE memory_schedule s SET running = false, lease_until = NULL, attempts = 0,
			due_at = CASE WHEN EXISTS (SELECT 1 FROM memory_turns t WHERE t.owner_id = s.owner_id AND t.conversation_id = s.conversation_id AND t.answer_id IS NOT NULL)
			THEN s.due_at ELSE 'infinity'::timestamptz END
			WHERE s.owner_id = ? AND s.conversation_id = ?`, event.OwnerID, event.ConversationID).Error
	})
}

// RunBatch 只在租约认领后读取一批，模型调用在事务外；失败交给现有投递重试。
func (extractor *Extractor) RunBatch(ctx context.Context, event BatchEvent) (resultErr error) {
	if err := event.validate(); err != nil {
		return err
	}
	select {
	case extractor.parallel <- struct{}{}:
		defer func() { <-extractor.parallel }()
	default:
		return errors.New("memory extraction busy")
	}
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	settings, err := extractor.preferences.Settings(readCtx, event.OwnerID, event.ConversationID)
	if err != nil || settings.Mode == "off" || settings.ConversationOff {
		return err
	}
	repo := extractor.preferences.repo
	turns, err := repo.startBatch(readCtx, event)
	if err != nil || len(turns) == 0 {
		return err
	}
	defer func() {
		if resultErr != nil {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			resultErr = errors.Join(resultErr, repo.releaseBatch(releaseCtx, event))
		}
	}()
	var eligible []batchTurn
	var query strings.Builder
	for index, turn := range turns {
		source, err := extractor.sources.ReadMemoryTurn(readCtx, event.OwnerID, event.ConversationID, turn.MessageID, turn.AnswerID)
		if err != nil {
			return err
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
		query.WriteString(turn.UserText + " ")
	}
	var proposals map[int64][]openProposal
	var related []Memory
	if len(eligible) > 0 {
		related, err = repo.related(readCtx, event.OwnerID, query.String(), 14)
		if err != nil {
			return err
		}
		input, err := json.Marshal(map[string]any{"turns": eligible, "related_memories": related})
		if err != nil {
			return err
		}
		target, err := extractor.models.Resolve(readCtx, event.OwnerID, &eligible[len(eligible)-1].ModelID)
		if err != nil {
			return fmt.Errorf("resolve batch extraction model: %w", err)
		}
		output, err := generateExtraction(ctx, target, batchExtractPrompt, string(input))
		if err != nil {
			return err
		}
		proposals, err = decodeBatchProposals(eligible, output)
		if err != nil {
			return err
		}
	}
	writeCtx, cancelWrite := context.WithTimeout(ctx, 5*time.Second)
	defer cancelWrite()
	return repo.commitBatch(writeCtx, event, turns, proposals, related)
}
