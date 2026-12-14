package mcp

import (
	"context"
	"errors"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/gorm"

	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
)

// Refresh can test a disabled connection. Its catalog becomes usable only
// after the account enables both the connection and individual tools.
func (s *Service) Refresh(ctx context.Context, ownerID, id int64) (ConnectionView, error) {
	if err := s.checkOwner(ownerID); err != nil {
		return ConnectionView{}, err
	}
	start, err := findConnection(s.db.WithContext(ctx), ownerID, id)
	if err != nil {
		return ConnectionView{}, err
	}
	release, err := s.refreshes.acquire(ctx, ownerID, 1)
	if err != nil {
		return ConnectionView{}, err
	}
	defer release()

	discovery, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	candidates, err := s.discover(discovery, start)
	if err != nil {
		return ConnectionView{}, err
	}
	var view ConnectionView
	err = s.db.WithContext(discovery).Transaction(func(tx *gorm.DB) error {
		current, err := findConnection(lockRow(tx), ownerID, id)
		if err != nil {
			return err
		}
		if current.Version != start.Version || current.CatalogVersion != start.CatalogVersion {
			return ErrConflict
		}
		if err := replaceCatalog(tx, current, candidates); err != nil {
			return err
		}
		result := tx.Model(&connection{}).
			Where("owner_id = ? AND id = ? AND version = ? AND catalog_version = ?", ownerID, id, start.Version, start.CatalogVersion).
			UpdateColumn("catalog_version", start.CatalogVersion+1)
		if err := checkUpdate("advance MCP catalog version", result); err != nil {
			return err
		}
		tools, err := connectionTools(tx, ownerID, id)
		if err == nil {
			view = current.view(tools)
		}
		return err
	})
	if err != nil {
		return ConnectionView{}, err
	}
	return view, nil
}

func (s *Service) discover(ctx context.Context, c connection) ([]tool, error) {
	session, remote, token, err := s.openToolCatalog(ctx, c, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = session.Close() }()
	if len(remote) > maxCatalogTools {
		return nil, platformmcp.ErrToolDirectory
	}
	candidates := make([]tool, 0, len(remote))
	names := make(map[string]bool, len(remote))
	for _, definition := range remote {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		candidate, err := catalogTool(definition, token)
		if err != nil {
			return nil, err
		}
		if names[candidate.Name] {
			return nil, platformmcp.ErrToolDirectory
		}
		names[candidate.Name] = true
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}

// openToolCatalog may reopen authentication before any tools/call is sent.
// The actual tool execution and approved write receipt use the single session
// returned here. They never refresh and replay a submitted tool request.
func (s *Service) openToolCatalog(ctx context.Context, c connection, args []byte) (remoteSession, []*sdk.Tool, string, error) {
	token, err := s.connectionToken(ctx, c)
	if err != nil {
		return nil, nil, "", err
	}
	session, tools, err := s.listRemoteTools(ctx, c.Endpoint, token, args)
	if c.AuthMode == authOAuth && errors.Is(err, platformmcp.ErrUnauthorized) {
		token, err = s.oauthToken(ctx, c, token)
		if err != nil {
			return nil, nil, "", err
		}
		session, tools, err = s.listRemoteTools(ctx, c.Endpoint, token, args)
	}
	return session, tools, token, err
}

func (s *Service) listRemoteTools(ctx context.Context, endpoint, token string, args []byte) (remoteSession, []*sdk.Tool, error) {
	if containsCredential(args, token) {
		return nil, nil, ErrInvalid
	}
	session, err := s.openSession(ctx, endpoint, token)
	if err != nil {
		return nil, nil, safeRemoteError(err)
	}
	tools, err := session.ListTools(ctx)
	if err != nil {
		_ = session.Close()
		return nil, nil, safeRemoteError(err)
	}
	return session, tools, nil
}

func replaceCatalog(tx *gorm.DB, c connection, candidates []tool) error {
	existing, err := connectionTools(tx, c.OwnerID, c.ID)
	if err != nil {
		return err
	}
	byName := make(map[string]tool, len(existing))
	for _, t := range existing {
		byName[t.Name] = t
	}
	for _, next := range candidates {
		next.OwnerID = c.OwnerID
		next.ConnectionID = c.ID
		current, exists := byName[next.Name]
		delete(byName, next.Name)
		if !exists {
			if err := tx.Create(&next).Error; err != nil {
				return storageError("insert MCP tool", err)
			}
			continue
		}
		if current.Fingerprint == next.Fingerprint {
			continue
		}
		next.Version = current.Version + 1
		result := tx.Model(&tool{}).
			Where("owner_id = ? AND connection_id = ? AND id = ? AND version = ?", c.OwnerID, c.ID, current.ID, current.Version).
			Select("Description", "Schema", "Annotations", "Fingerprint", "Version", "Policy", "UnsupportedReason", "BlocksTrustedRead").
			Updates(next)
		if err := checkUpdate("replace MCP tool definition", result); err != nil {
			return err
		}
	}
	for _, removed := range byName {
		result := tx.Where("owner_id = ? AND connection_id = ? AND id = ? AND version = ?",
			c.OwnerID, c.ID, removed.ID, removed.Version).Delete(&tool{})
		if err := checkUpdate("remove MCP tool", result); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) SetPolicy(ctx context.Context, ownerID, connectionID, toolID, version int64, policy Policy) (ToolView, error) {
	if err := s.checkOwner(ownerID); err != nil {
		return ToolView{}, err
	}
	var view ToolView
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := findConnection(lockRow(tx), ownerID, connectionID); err != nil {
			return err
		}
		t, err := findTool(lockRow(tx), ownerID, connectionID, toolID)
		if err != nil {
			return err
		}
		if version <= 0 {
			return ErrInvalid
		}
		if version != t.Version {
			return ErrConflict
		}
		switch policy {
		case PolicyDisabled:
		case PolicyApprovalRequired, PolicyTrustedRead, PolicyTrustedAll:
			if t.UnsupportedReason != "" || len(t.Schema) == 0 || policy == PolicyTrustedRead && t.BlocksTrustedRead {
				return ErrInvalid
			}
		default:
			return ErrInvalid
		}
		if policy != t.Policy {
			result := tx.Model(&tool{}).
				Where("owner_id = ? AND connection_id = ? AND id = ? AND version = ?", ownerID, connectionID, toolID, version).
				Updates(map[string]any{"policy": policy, "version": version + 1})
			if err := checkUpdate("update MCP tool policy", result); err != nil {
				return err
			}
			t.Policy = policy
			t.Version++
		}
		view = t.view()
		return nil
	})
	if err != nil {
		return ToolView{}, err
	}
	return view, nil
}

// Drop the upstream error chain so callers cannot disclose remote text.
func safeRemoteError(err error) error {
	var version *platformmcp.ProtocolVersionError
	if errors.As(err, &version) {
		return version
	}
	for _, category := range []error{
		context.Canceled, context.DeadlineExceeded, platformmcp.ErrUnauthorized, platformmcp.ErrAuthentication, platformmcp.ErrRateLimited,
		platformmcp.ErrProtocolVersion, platformmcp.ErrToolsCapability, platformmcp.ErrProtocol,
		platformmcp.ErrToolDirectory, platformmcp.ErrResponseLimit,
		platformmcp.ErrInvalidEndpoint, platformmcp.ErrDestinationBlocked, platformmcp.ErrRedirect,
	} {
		if errors.Is(err, category) {
			return category
		}
	}
	return platformmcp.ErrUnavailable
}
