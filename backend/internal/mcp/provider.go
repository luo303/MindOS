package mcp

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
)

// Provider is one row of the deployment-maintained built-in MCP provider
// catalog (mcp_providers). ClientSecretCipher is sealed with the deployment's
// master cipher under the provider AAD and never leaves the service through
// ProviderView.
type Provider struct {
	ID                    int64
	Slug                  string
	Name                  string
	Description           string
	DocsURL               string `gorm:"column:docs_url"`
	AuthMode              string `gorm:"column:auth_mode"`
	Endpoint              string
	AuthorizationEndpoint string `gorm:"column:authorization_endpoint"`
	TokenEndpoint         string `gorm:"column:token_endpoint"`
	TokenAuthMethods      string `gorm:"column:token_auth_methods"`
	Scopes                string
	Issuer                string
	RequireIssuer         bool   `gorm:"column:require_issuer"`
	ClientID              string `gorm:"column:client_id"`
	ClientSecretCipher    []byte `gorm:"column:client_secret_cipher"`
	Enabled               bool
	SortOrder             int `gorm:"column:sort_order"`
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

func (Provider) TableName() string { return "mcp_providers" }

// ProviderView is the credential-free projection of a provider. Configured is
// recomputed on every read so a deployment-side change is reflected without a
// restart.
type ProviderView struct {
	ID          int64  `json:"id"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	DocsURL     string `json:"docs_url"`
	AuthMode    string `json:"auth_mode"`
	Enabled     bool   `json:"enabled"`
	Configured  bool   `json:"configured"`
}

func (p Provider) view() ProviderView {
	return ProviderView{
		ID: p.ID, Slug: p.Slug, Name: p.Name, Description: p.Description, DocsURL: p.DocsURL,
		AuthMode: p.AuthMode, Enabled: p.Enabled, Configured: p.configured(),
	}
}

// configured reports whether the provider is currently connectable: enabled,
// with full credentials and public HTTPS endpoints. It is a pure syntactic
// check (no DNS lookups), so the list interface never touches the network.
func (p Provider) configured() bool {
	if !p.Enabled || p.ClientID == "" || len(p.ClientSecretCipher) == 0 {
		return false
	}
	for _, endpoint := range []string{p.Endpoint, p.AuthorizationEndpoint, p.TokenEndpoint} {
		if _, err := platformmcp.NormalizeEndpoint(endpoint); err != nil {
			return false
		}
	}
	return true
}

// LoadProviders reads the whole catalog ordered for display. It returns an
// empty slice — not an error — when MCP is disabled or the table is empty; the
// HTTP layer decides how to surface the disabled state.
func (s *Service) LoadProviders(ctx context.Context) ([]Provider, error) {
	if !s.enabled {
		return []Provider{}, nil
	}
	providers := make([]Provider, 0)
	err := s.db.WithContext(ctx).Order("sort_order, id").Find(&providers).Error
	if err != nil {
		return nil, storageError("list MCP providers", err)
	}
	return providers, nil
}

// ListProviders returns the credential-free provider catalog for the settings
// page. Configured is recomputed per row, so a deployment-side change is
// reflected on the next request without a restart. MCP being disabled is
// surfaced as ErrDisabled (the handler maps it to MCP_DISABLED), unlike
// LoadProviders which treats it as an empty catalog.
func (s *Service) ListProviders(ctx context.Context) ([]ProviderView, error) {
	if !s.enabled {
		return nil, ErrDisabled
	}
	providers, err := s.LoadProviders(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]ProviderView, 0, len(providers))
	for _, p := range providers {
		views = append(views, p.view())
	}
	return views, nil
}

// resolveProvider loads one provider row by slug for connect and OAuth
// flows. Callers are expected to run it inside the connection transaction.
func resolveProvider(db *gorm.DB, slug string) (Provider, error) {
	var p Provider
	err := db.Where("slug = ?", slug).Take(&p).Error
	return p, storageError("find MCP provider", err)
}

// ProviderAAD returns the AEAD context for a provider's client secret. It is
// distinct from oauthAAD so a connection and its provider never share one
// ciphertext, and a rotated provider secret never affects existing
// connections (design: 凭据复制与 AAD).
//
// It is exported for the deployment CLI (internal/providercli) so the server
// and the CLI seal/unseal with the same context: a drifted convention would
// silently make stored secrets undecipherable at runtime instead of failing
// to compile.
func ProviderAAD(providerID int64) []byte {
	return fmt.Appendf(nil, "mindos:mcp-provider:secret:%d", providerID)
}

// Configured reports whether the provider is currently connectable: enabled,
// with full credentials and public HTTPS endpoints. It is exported for the
// deployment CLI's list output so both surfaces share one definition of
// "ready".
func (p Provider) Configured() bool { return p.configured() }

// decryptProviderSecret re-encrypts a provider's client secret under a new
// connection's AAD. The plaintext appears only in memory, never in a view.
func (s *Service) decryptProviderSecret(p Provider) (string, error) {
	if len(p.ClientSecretCipher) == 0 {
		return "", nil
	}
	secret, err := s.cipher.Decrypt(p.ClientSecretCipher, ProviderAAD(p.ID))
	if err != nil || secret == "" || validateToken(secret) != nil {
		return "", ErrCredential
	}
	return secret, nil
}
