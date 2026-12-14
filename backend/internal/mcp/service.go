// Package mcp owns account-scoped MCP connections and tool authorizations.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
)

const discoveryTimeout = 20 * time.Second

var (
	ErrDisabled            = errors.New("MCP is disabled for this deployment")
	ErrNotFound            = errors.New("MCP resource not found")
	ErrConflict            = errors.New("MCP configuration or authorization changed")
	ErrInvalid             = errors.New("invalid MCP configuration or selection")
	ErrCredential          = errors.New("MCP credential is unavailable")
	ErrBusy                = errors.New("MCP account concurrency limit reached")
	ErrProviderUnavailable = errors.New("MCP provider is not configured for this deployment")
	errProviderEdit        = fmt.Errorf("%w: provider connection configuration is fixed", ErrInvalid)
	errEndpointCredential  = fmt.Errorf("%w: a new endpoint requires an explicit bearer_token", ErrInvalid)
)

type credentialCipher interface {
	Encrypt(plain string, aad []byte) ([]byte, error)
	Decrypt(blob []byte, aad []byte) (string, error)
}

type remoteSession interface {
	ListTools(context.Context) ([]*sdk.Tool, error)
	CallTool(context.Context, string, json.RawMessage) (*sdk.CallToolResult, error)
	Close() error
}

type Service struct {
	db          *gorm.DB
	cipher      credentialCipher
	openSession func(context.Context, string, string) (remoteSession, error)
	enabled     bool
	refreshes   accountLimit
	calls       accountLimit
	oauth       *oauthService
}

func NewService(db *gorm.DB, cipher credentialCipher, client *platformmcp.Client, enabled bool) *Service {
	return &Service{
		// Even slow or failed SQL can contain upstream metadata and credentials.
		db:     db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}),
		cipher: cipher, enabled: enabled,
		openSession: func(ctx context.Context, endpoint, token string) (remoteSession, error) {
			return client.Connect(ctx, endpoint, token)
		},
	}
}

type CreateInput struct {
	Name              string `json:"name"`
	Endpoint          string `json:"endpoint"`
	BearerToken       string `json:"bearer_token"`
	AuthMode          string `json:"auth_mode"`
	OAuthClientID     string `json:"oauth_client_id"`
	OAuthIssuer       string `json:"oauth_issuer"`
	OAuthClientSecret string `json:"oauth_client_secret"`
}

type UpdateInput struct {
	Name              *string `json:"name"`
	Endpoint          *string `json:"endpoint"`
	BearerToken       *string `json:"bearer_token"`
	Enabled           *bool   `json:"enabled"`
	AuthMode          *string `json:"auth_mode"`
	OAuthClientID     *string `json:"oauth_client_id"`
	OAuthIssuer       *string `json:"oauth_issuer"`
	OAuthClientSecret *string `json:"oauth_client_secret"`
}

func (s *Service) checkOwner(ownerID int64) error {
	if !s.enabled {
		return ErrDisabled
	}
	if ownerID <= 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) List(ctx context.Context, ownerID int64) ([]ConnectionView, error) {
	if err := s.checkOwner(ownerID); err != nil {
		return nil, err
	}
	items := make([]ConnectionView, 0)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var connections []connection
		if err := tx.Where("owner_id = ?", ownerID).Order("id").Find(&connections).Error; err != nil {
			return storageError("list MCP connections", err)
		}
		var tools []tool
		if err := tx.Where("owner_id = ?", ownerID).Order("id").Find(&tools).Error; err != nil {
			return storageError("list MCP tools", err)
		}
		byConnection := make(map[int64][]tool)
		for _, t := range tools {
			byConnection[t.ConnectionID] = append(byConnection[t.ConnectionID], t)
		}
		for _, c := range connections {
			items = append(items, c.view(byConnection[c.ID]))
		}
		return nil
	}, &catalogRead)
	return items, err
}

func (s *Service) Create(ctx context.Context, ownerID int64, in CreateInput) (ConnectionView, error) {
	if err := s.checkOwner(ownerID); err != nil {
		return ConnectionView{}, err
	}
	name, err := connectionName(in.Name)
	if err != nil {
		return ConnectionView{}, err
	}
	endpoint, err := connectionEndpoint(in.Endpoint)
	if err != nil {
		return ConnectionView{}, err
	}
	if err := validateToken(in.BearerToken); err != nil {
		return ConnectionView{}, err
	}
	mode := in.AuthMode
	if mode == "" {
		mode = authBearer
	}
	c := connection{OwnerID: ownerID, Name: name, Endpoint: endpoint, Version: 1, CatalogVersion: 1, AuthMode: mode}
	if mode == authOAuth {
		if s.oauth == nil {
			return ConnectionView{}, ErrOAuthDisabled
		}
		if in.BearerToken != "" || !validOAuthConfig(in.OAuthClientID, in.OAuthIssuer, in.OAuthClientSecret) {
			return ConnectionView{}, ErrInvalidOAuthConfig
		}
		c.OAuthClientID, c.OAuthIssuer = in.OAuthClientID, in.OAuthIssuer
	} else if mode != authBearer || in.OAuthClientID != "" || in.OAuthIssuer != "" || in.OAuthClientSecret != "" {
		return ConnectionView{}, ErrInvalidOAuthConfig
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&c).Error; err != nil {
			return storageError("create MCP connection", err)
		}
		if mode == authOAuth && in.OAuthClientSecret != "" {
			c.OAuthSecretCipher, err = s.sealOAuth(c, "secret", in.OAuthClientSecret)
			if err != nil {
				return err
			}
			return checkUpdate("store MCP OAuth client secret", tx.Model(&connection{}).
				Where("owner_id = ? AND id = ?", ownerID, c.ID).UpdateColumn("oauth_secret_cipher", c.OAuthSecretCipher))
		}
		if in.BearerToken == "" {
			return nil
		}
		c.BearerCipher, err = s.encryptToken(c, in.BearerToken)
		if err != nil {
			return err
		}
		result := tx.Model(&connection{}).Where("owner_id = ? AND id = ?", ownerID, c.ID).
			UpdateColumn("bearer_cipher", c.BearerCipher)
		return checkUpdate("store MCP credential", result)
	})
	if err != nil {
		return ConnectionView{}, err
	}
	return c.view(nil), nil
}

func (s *Service) Update(ctx context.Context, ownerID, id int64, in UpdateInput) (ConnectionView, error) {
	if err := s.checkOwner(ownerID); err != nil {
		return ConnectionView{}, err
	}
	var view ConnectionView
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := findConnection(lockRow(tx), ownerID, id)
		if err != nil {
			return err
		}
		next, clearCatalog, err := s.updateConnection(current, in)
		if err != nil {
			return err
		}
		if clearCatalog {
			err := tx.Where("owner_id = ? AND connection_id = ?", ownerID, id).Delete(&tool{}).Error
			if err != nil {
				return storageError("clear MCP catalog", err)
			}
		}
		result := tx.Model(&connection{}).Where("owner_id = ? AND id = ? AND version = ?", ownerID, id, current.Version).
			Select("Name", "Endpoint", "BearerCipher", "Enabled", "Version", "AuthMode", "OAuthClientID", "OAuthIssuer",
				"OAuthSecretCipher", "OAuthGrantCipher", "OAuthRefreshUntil").Updates(next)
		if err := checkUpdate("update MCP connection", result); err != nil {
			return err
		}
		tools, err := connectionTools(tx, ownerID, id)
		if err == nil {
			view = next.view(tools)
		}
		return err
	})
	if err != nil {
		return ConnectionView{}, err
	}
	return view, nil
}

func (s *Service) updateConnection(current connection, in UpdateInput) (connection, bool, error) {
	next := current
	var err error
	if in.Name != nil {
		next.Name, err = connectionName(*in.Name)
		if err != nil {
			return connection{}, false, err
		}
	}
	if in.Endpoint != nil {
		next.Endpoint, err = connectionEndpoint(*in.Endpoint)
		if err != nil {
			return connection{}, false, err
		}
	}
	endpointChanged := current.Endpoint != next.Endpoint
	if in.AuthMode != nil {
		next.AuthMode = *in.AuthMode
	}
	if in.Enabled != nil {
		next.Enabled = *in.Enabled
	}
	if current.Provider != nil {
		if in.Endpoint != nil || in.AuthMode != nil || in.BearerToken != nil ||
			in.OAuthClientID != nil || in.OAuthIssuer != nil || in.OAuthClientSecret != nil {
			return connection{}, false, errProviderEdit
		}
		if in.Enabled != nil && next.Enabled {
			if s.oauth == nil {
				return connection{}, false, ErrOAuthDisabled
			}
			if len(next.OAuthGrantCipher) == 0 {
				return connection{}, false, ErrOAuthRequired
			}
		}
		if current.Enabled != next.Enabled {
			next.Version++
		}
		return next, false, nil
	}
	if next.AuthMode == authOAuth {
		return s.updateOAuthConnection(current, next, in, endpointChanged)
	}
	if next.AuthMode != authBearer || in.OAuthClientID != nil || in.OAuthIssuer != nil || in.OAuthClientSecret != nil {
		return connection{}, false, ErrInvalidOAuthConfig
	}
	if current.AuthMode == authOAuth {
		next.OAuthClientID, next.OAuthIssuer = "", ""
		next.OAuthSecretCipher, next.OAuthGrantCipher, next.OAuthRefreshUntil = nil, nil, nil
		next.Enabled = false
	}
	if endpointChanged && len(current.BearerCipher) != 0 && in.BearerToken == nil {
		return connection{}, false, errEndpointCredential
	}
	credentialChanged := false
	if in.BearerToken != nil {
		if err := validateToken(*in.BearerToken); err != nil {
			return connection{}, false, err
		}
		oldToken, decryptErr := s.bearerToken(current)
		credentialChanged = decryptErr != nil || oldToken != *in.BearerToken
		if credentialChanged {
			next.BearerCipher, err = s.encryptToken(current, *in.BearerToken)
			if err != nil {
				return connection{}, false, err
			}
		}
	}
	clearCatalog := endpointChanged || credentialChanged || next.AuthMode != current.AuthMode
	if clearCatalog || current.Enabled != next.Enabled {
		next.Version++
	}
	return next, clearCatalog, nil
}

func (s *Service) Delete(ctx context.Context, ownerID, id int64) error {
	if err := s.checkOwner(ownerID); err != nil {
		return err
	}
	result := s.db.WithContext(ctx).Where("owner_id = ? AND id = ?", ownerID, id).Delete(&connection{})
	if result.Error == nil && result.RowsAffected == 0 {
		return ErrNotFound
	}
	return storageError("delete MCP connection", result.Error)
}

func connectionName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 200 || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return "", fmt.Errorf("%w: invalid name", ErrInvalid)
	}
	return name, nil
}

func connectionEndpoint(address string) (string, error) {
	endpoint, err := platformmcp.NormalizeEndpoint(address)
	if err != nil || len(endpoint) > 2048 {
		return "", fmt.Errorf("%w: invalid public HTTPS endpoint", ErrInvalid)
	}
	return endpoint, nil
}

func validateToken(token string) error {
	if len(token) > 4096 || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return fmt.Errorf("%w: invalid bearer_token", ErrInvalid)
	}
	return nil
}

func credentialAAD(ownerID, connectionID int64) []byte {
	return fmt.Appendf(nil, "mindos:mcp_connection:v1:%d:%d", ownerID, connectionID)
}

func (s *Service) encryptToken(c connection, token string) ([]byte, error) {
	if token == "" {
		return nil, nil
	}
	sealed, err := s.cipher.Encrypt(token, credentialAAD(c.OwnerID, c.ID))
	if err != nil {
		return nil, ErrCredential
	}
	return sealed, nil
}

func (s *Service) bearerToken(c connection) (string, error) {
	if len(c.BearerCipher) == 0 {
		return "", nil
	}
	token, err := s.cipher.Decrypt(c.BearerCipher, credentialAAD(c.OwnerID, c.ID))
	if err != nil || token == "" || validateToken(token) != nil {
		return "", ErrCredential
	}
	return token, nil
}

type accountLimit struct {
	mu     sync.Mutex
	active map[int64]int
}

func (l *accountLimit) acquire(ctx context.Context, ownerID int64, limit int) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active[ownerID] >= limit {
		return nil, ErrBusy
	}
	if l.active == nil {
		l.active = make(map[int64]int)
	}
	l.active[ownerID]++
	return sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.active[ownerID]--
		if l.active[ownerID] == 0 {
			delete(l.active, ownerID)
		}
	}), nil
}

// AcquireCall reserves one outbound tool call for this account. Hold the
// reservation from preflight through session cleanup.
func (s *Service) AcquireCall(ctx context.Context, ownerID int64) (func(), error) {
	if err := s.checkOwner(ownerID); err != nil {
		return nil, err
	}
	return s.calls.acquire(ctx, ownerID, 2)
}
