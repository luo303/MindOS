package mcp

import (
	"database/sql"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Read both tables from the same committed catalog.
var catalogRead = sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}

func findConnection(db *gorm.DB, ownerID, id int64) (connection, error) {
	var c connection
	err := db.Where("owner_id = ? AND id = ?", ownerID, id).Take(&c).Error
	return c, storageError("find MCP connection", err)
}

func findTool(db *gorm.DB, ownerID, connectionID, toolID int64) (tool, error) {
	var t tool
	err := db.Where("owner_id = ? AND connection_id = ? AND id = ?", ownerID, connectionID, toolID).Take(&t).Error
	return t, storageError("find MCP tool", err)
}

func connectionTools(db *gorm.DB, ownerID, connectionID int64) ([]tool, error) {
	var tools []tool
	err := db.Where("owner_id = ? AND connection_id = ?", ownerID, connectionID).Order("id").Find(&tools).Error
	return tools, storageError("list MCP tools", err)
}

// Every catalog mutation and send permit locks the connection before its tools.
func lockRow(db *gorm.DB) *gorm.DB {
	return db.Clauses(clause.Locking{Strength: "UPDATE"})
}

func storageError(op string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return ErrNotFound
	default:
		return fmt.Errorf("%s: %w", op, err)
	}
}

func checkUpdate(op string, result *gorm.DB) error {
	if result.Error != nil {
		return storageError(op, result.Error)
	}
	if result.RowsAffected != 1 {
		return ErrConflict
	}
	return nil
}
