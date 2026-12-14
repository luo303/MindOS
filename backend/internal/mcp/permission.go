package mcp

import (
	"context"

	"gorm.io/gorm"
)

// SetPermission applies one connection-level preset to every supported tool.
// It is intentionally idempotent: unchanged tools keep their version.
func (s *Service) SetPermission(ctx context.Context, ownerID, connectionID int64, mode Permission) (ConnectionView, error) {
	if err := s.checkOwner(ownerID); err != nil {
		return ConnectionView{}, err
	}
	switch mode {
	case PermissionAlwaysAsk, PermissionReadOnly, PermissionAll:
	default:
		return ConnectionView{}, ErrInvalid
	}
	var view ConnectionView
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		c, err := findConnection(lockRow(tx), ownerID, connectionID)
		if err != nil {
			return err
		}
		// Lock tools in the same order as SetPolicy (connection first, then rows).
		tools, err := connectionTools(lockRow(tx), ownerID, connectionID)
		if err != nil {
			return err
		}
		supported := 0
		for _, t := range tools {
			if permissionSupported(t) {
				supported++
			}
		}
		if supported == 0 {
			return ErrInvalid
		}
		for index := range tools {
			t := &tools[index]
			if !permissionSupported(*t) {
				continue
			}
			target := targetPolicy(*t, mode)
			if t.Policy == target {
				continue
			}
			result := tx.Model(&tool{}).
				Where("owner_id = ? AND connection_id = ? AND id = ? AND version = ?",
					ownerID, connectionID, t.ID, t.Version).
				Updates(map[string]any{"policy": target, "version": t.Version + 1})
			if err := checkUpdate("update MCP connection permission", result); err != nil {
				return err
			}
			t.Policy = target
			t.Version++
		}
		view = c.view(tools)
		return nil
	})
	if err != nil {
		return ConnectionView{}, err
	}
	return view, nil
}

func permissionSupported(t tool) bool {
	return t.UnsupportedReason == "" && len(t.Schema) != 0
}

func targetPolicy(t tool, mode Permission) Policy {
	switch mode {
	case PermissionAlwaysAsk:
		return PolicyApprovalRequired
	case PermissionReadOnly:
		if !t.BlocksTrustedRead {
			return PolicyTrustedRead
		}
		return PolicyApprovalRequired
	default:
		return PolicyTrustedAll
	}
}
