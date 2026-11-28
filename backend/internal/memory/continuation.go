package memory

import (
	"context"
	"strings"

	"gorm.io/gorm"
)

const extractionMinWindow = 128

func extractionWindow(text string, offset, size int) (string, int) {
	runes := []rune(text)
	if offset >= len(runes) {
		return "", 0
	}
	end := min(offset+size, len(runes))
	if end == len(runes) {
		return string(runes[offset:end]), 0
	}
	for cut := end - 1; cut >= offset+size*3/4; cut-- {
		if strings.ContainsRune("。！？；.!?;\n", runes[cut]) {
			return string(runes[offset : cut+1]), cut + 1
		}
	}
	return string(runes[offset:end]), end - min(size/4, 80)
}

func (repo *Repository) splitBatch(ctx context.Context, event BatchEvent, turns []batchTurn) (bool, error) {
	batchLimit, windowSize := 1, 0
	if len(turns) > 1 {
		batchLimit = len(turns) / 2
	} else {
		length := len([]rune(turns[0].UserText))
		if length <= extractionMinWindow {
			return false, nil
		}
		windowSize = max(extractionMinWindow, length/2)
	}
	var split bool
	err := repo.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 先锁调度行再改窗口；已经失效的代次不能重排新一代。
		result := tx.Exec(`UPDATE memory_schedule SET batch_limit = ?, running = false, lease_until = NULL, attempts = 0
			WHERE owner_id = ? AND conversation_id = ? AND generation = ? AND running`, batchLimit, event.OwnerID, event.ConversationID, event.Generation)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		split = true
		if windowSize == 0 {
			return nil
		}
		return tx.Exec(`UPDATE memory_turns SET window_size = ? WHERE owner_id = ? AND conversation_id = ? AND message_id = ?`,
			windowSize, event.OwnerID, event.ConversationID, turns[0].MessageID).Error
	})
	return split && err == nil, err
}
