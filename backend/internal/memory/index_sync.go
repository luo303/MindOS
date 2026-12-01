package memory

import (
	"fmt"

	"github.com/luo303/mindos/backend/internal/outbox"
	"gorm.io/gorm"
)

// IndexSyncTopic identifies requests to refresh the current memory projection.
const IndexSyncTopic = "search.memory.sync"

func (repo *Repository) enqueueIndexSync(tx *gorm.DB, owner, id int64, version int) error {
	if !repo.syncIndex {
		return nil
	}
	return outbox.AppendTx(tx.Statement.Context, tx, outbox.New(IndexSyncTopic, fmt.Sprintf("%d:%d", owner, id), map[string]any{
		"owner_id": owner, "memory_id": id, "version": version,
	}))
}
