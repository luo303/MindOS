package mcp

import (
	"context"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// LoadTools snapshots the authorized catalog for the selected connections.
func (s *Service) LoadTools(ctx context.Context, ownerID int64, connectionIDs []int64) ([]ToolBinding, error) {
	bindings := make([]ToolBinding, 0)
	if len(connectionIDs) == 0 {
		return bindings, nil
	}
	if err := s.checkOwner(ownerID); err != nil {
		return nil, err
	}
	seen := make(map[int64]bool)
	ids := make([]int64, 0, len(connectionIDs))
	for _, id := range connectionIDs {
		if id <= 0 {
			return nil, ErrInvalid
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, id := range ids {
			c, err := findConnection(tx, ownerID, id)
			if err != nil {
				return err
			}
			if !c.Enabled {
				return fmt.Errorf("%w: selected MCP connection is disabled", ErrInvalid)
			}
			if c.AuthMode == authOAuth && s.oauth == nil {
				return ErrOAuthDisabled
			}
			tools, err := connectionTools(tx, ownerID, id)
			if err != nil {
				return err
			}
			before := len(bindings)
			for _, t := range tools {
				if t.authorized() {
					bindings = append(bindings, t.binding(c))
				}
			}
			if len(bindings) == before {
				return fmt.Errorf("%w: selected MCP connection has no authorized tools", ErrInvalid)
			}
		}
		return nil
	}, &catalogRead)
	if err != nil {
		return nil, err
	}
	return bindings, nil
}

// LoadEnabledTools snapshots all authorized tools without contacting their services.
func (s *Service) LoadEnabledTools(ctx context.Context, ownerID int64) ([]ToolBinding, error) {
	if err := s.checkOwner(ownerID); err != nil {
		return nil, err
	}
	var bindings []ToolBinding
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var connections []connection
		enabled := tx.Model(&connection{}).Where("owner_id = ? AND enabled", ownerID)
		if s.oauth == nil {
			enabled = enabled.Where("auth_mode = ?", authBearer)
		}
		if err := enabled.Session(&gorm.Session{}).Select("id", "name", "endpoint", "version").Find(&connections).Error; err != nil {
			return storageError("load enabled MCP connections", err)
		}
		if len(connections) == 0 {
			return nil
		}
		byID := make(map[int64]connection, len(connections))
		for _, c := range connections {
			byID[c.ID] = c
		}
		var tools []tool
		if err := tx.Where("owner_id = ? AND policy <> ? AND connection_id IN (?)", ownerID, PolicyDisabled, enabled.Select("id")).
			Order("connection_id, id").Find(&tools).Error; err != nil {
			return storageError("load enabled MCP tools", err)
		}
		for _, t := range tools {
			if t.authorized() {
				bindings = append(bindings, t.binding(byID[t.ConnectionID]))
			}
		}
		return nil
	}, &catalogRead)
	if err != nil {
		return nil, err
	}
	return bindings, nil
}

func (t tool) authorized() bool {
	return t.UnsupportedReason == "" && len(t.Schema) != 0 &&
		(t.Policy == PolicyApprovalRequired || t.Policy == PolicyTrustedAll ||
			t.Policy == PolicyTrustedRead && !t.BlocksTrustedRead)
}

// ValidateBinding verifies the current local authorization for a snapshot.
func (s *Service) ValidateBinding(ctx context.Context, ownerID int64, binding ToolBinding) error {
	_, _, err := s.loadBinding(ctx, ownerID, binding)
	return err
}

func (s *Service) loadBinding(ctx context.Context, ownerID int64, binding ToolBinding) (connection, tool, error) {
	if err := s.checkOwner(ownerID); err != nil {
		return connection{}, tool{}, err
	}
	var c connection
	var t tool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		c, t, err = bindingTarget(tx, ownerID, binding, false)
		return err
	}, &catalogRead)
	if err != nil {
		return connection{}, tool{}, err
	}
	return c, t, nil
}

// ValidateBindingTx holds both authorization rows until the caller's send
// permit transaction ends. The caller must perform network I/O after commit.
func (s *Service) ValidateBindingTx(ctx context.Context, tx *gorm.DB, ownerID int64, binding ToolBinding) error {
	if err := s.checkOwner(ownerID); err != nil {
		return err
	}
	tx = tx.Session(&gorm.Session{NewDB: true, Context: ctx, Logger: logger.Default.LogMode(logger.Silent)})
	_, _, err := bindingTarget(tx, ownerID, binding, true)
	return err
}

func bindingTarget(tx *gorm.DB, ownerID int64, b ToolBinding, lock bool) (connection, tool, error) {
	if lock {
		tx = lockRow(tx).Session(&gorm.Session{})
	}
	c, err := findConnection(tx, ownerID, b.ConnectionID)
	if err != nil {
		return connection{}, tool{}, err
	}
	if !c.Enabled || c.Version != b.ConnectionVersion || c.Endpoint != b.Endpoint {
		return connection{}, tool{}, ErrConflict
	}
	t, err := findTool(tx, ownerID, c.ID, b.ToolID)
	if err != nil {
		return connection{}, tool{}, err
	}
	if !t.authorized() || t.Version != b.ToolVersion || t.Fingerprint != b.Fingerprint ||
		t.Name != b.Name || t.Policy != b.Policy {
		return connection{}, tool{}, ErrConflict
	}
	return c, t, nil
}
