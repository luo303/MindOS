package mcp

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
	"github.com/luo303/mindos/backend/internal/platform/oauth"
)

type providerConnectResult struct {
	Connection       ConnectionView `json:"connection"`
	AuthorizationURL string         `json:"authorization_url"`
}

// oauthPin binds one authorization to the catalog row and its OAuth settings.
// The flow stores no plaintext client secret.
type oauthPin struct {
	ProviderID int64
	ConfigHash [sha256.Size]byte
}

type pinnedOAuthConfig struct {
	pin      oauthPin
	provider oauth.Provider
	creds    oauth.Credentials
}

// ConnectProvider creates or reuses the account's connection and starts OAuth
// without discovering endpoints or performing any other outbound request.
func (s *Service) ConnectProvider(ctx context.Context, owner, session int64, slug string) (providerConnectResult, error) {
	if err := s.checkOAuthActor(owner, session); err != nil {
		return providerConnectResult{}, err
	}
	if slug == "" || len(slug) > 64 {
		return providerConnectResult{}, ErrNotFound
	}
	p, err := resolveProvider(s.db.WithContext(ctx), slug)
	if err != nil {
		return providerConnectResult{}, err
	}
	cfg, err := s.preparePinnedOAuth(p)
	if err != nil {
		return providerConnectResult{}, err
	}
	c, tools, err := s.upsertProviderConnection(ctx, owner, p, cfg)
	if err != nil {
		return providerConnectResult{}, err
	}
	address, err := s.startOAuth(ctx, c, session, cfg.provider, cfg.creds, &cfg.pin)
	if err != nil {
		return providerConnectResult{}, err
	}
	return providerConnectResult{Connection: c.view(tools), AuthorizationURL: address}, nil
}

func (s *Service) upsertProviderConnection(ctx context.Context, owner int64, p Provider, cfg pinnedOAuthConfig) (connection, []tool, error) {
	var c connection
	var tools []tool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		find := func() error {
			return lockRow(tx).Where("owner_id = ? AND provider = ?", owner, p.ID).Take(&c).Error
		}
		if err := find(); err == nil {
			tools, err = connectionTools(tx, owner, c.ID)
			return err
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return storageError("find provider connection", err)
		}

		name, err := connectionName(p.Name)
		if err != nil {
			return ErrProviderUnavailable
		}
		candidate := connection{
			OwnerID: owner, Name: name, Endpoint: cfg.creds.Resource,
			AuthMode: authOAuth, Provider: &p.ID, OAuthClientID: cfg.creds.ClientID,
			OAuthIssuer: cfg.provider.Issuer, Version: 1, CatalogVersion: 1,
		}
		insert := tx.Clauses(clause.OnConflict{
			Columns:     []clause.Column{{Name: "owner_id"}, {Name: "provider"}},
			TargetWhere: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "provider IS NOT NULL"}}},
			DoNothing:   true,
		}).Create(&candidate)
		if insert.Error != nil {
			return storageError("create provider connection", insert.Error)
		}
		if insert.RowsAffected == 0 {
			// The next statement sees the winner under READ COMMITTED. A plain
			// duplicate-key error would instead have aborted this transaction.
			if err := find(); err != nil {
				return storageError("find concurrent provider connection", err)
			}
			tools, err = connectionTools(tx, owner, c.ID)
			return err
		}
		c = candidate
		c.OAuthSecretCipher, err = s.sealOAuth(c, "secret", cfg.creds.ClientSecret)
		if err != nil {
			return err
		}
		return checkUpdate("store provider client secret", tx.Model(&connection{}).
			Where("owner_id = ? AND id = ?", owner, c.ID).UpdateColumn("oauth_secret_cipher", c.OAuthSecretCipher))
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	return c, tools, err
}

func loadProviderByID(db *gorm.DB, id int64) (Provider, error) {
	var p Provider
	err := db.Where("id = ?", id).Take(&p).Error
	return p, storageError("find MCP provider", err)
}

// providerConfigHash includes only OAuth-relevant fields. PostgreSQL text
// cannot contain NUL, so the variable-length cipher can safely follow them.
func providerConfigHash(p Provider) [sha256.Size]byte {
	fields := strings.Join([]string{p.Endpoint, p.AuthorizationEndpoint, p.TokenEndpoint, p.TokenAuthMethods,
		p.Scopes, p.Issuer, strconv.FormatBool(p.RequireIssuer), p.ClientID, ""}, "\x00")
	return sha256.Sum256(append([]byte(fields), p.ClientSecretCipher...))
}

func loadPinnedProvider(db *gorm.DB, pin oauthPin) (Provider, error) {
	p, err := loadProviderByID(db, pin.ProviderID)
	if err != nil {
		return Provider{}, err
	}
	if !p.Enabled {
		return Provider{}, ErrProviderUnavailable
	}
	if providerConfigHash(p) != pin.ConfigHash {
		return Provider{}, ErrConflict
	}
	return p, nil
}

func (s *Service) preparePinnedOAuth(p Provider) (pinnedOAuthConfig, error) {
	if !p.Enabled || p.ClientID == "" || len(p.ClientSecretCipher) == 0 {
		return pinnedOAuthConfig{}, ErrProviderUnavailable
	}
	endpoint, endpointErr := connectionEndpoint(p.Endpoint)
	authorize, authorizeErr := platformmcp.NormalizeEndpoint(p.AuthorizationEndpoint)
	token, tokenErr := platformmcp.NormalizeEndpoint(p.TokenEndpoint)
	if endpointErr != nil || authorizeErr != nil || tokenErr != nil {
		return pinnedOAuthConfig{}, ErrProviderUnavailable
	}
	if p.Issuer != "" {
		// Validate syntax but keep the exact string for the iss comparison.
		if _, err := platformmcp.NormalizeEndpoint(p.Issuer); err != nil || strings.TrimSpace(p.Issuer) != p.Issuer {
			return pinnedOAuthConfig{}, ErrProviderUnavailable
		}
	} else if p.RequireIssuer {
		return pinnedOAuthConfig{}, ErrProviderUnavailable
	}
	var methods []string
	var confidential bool
	for _, m := range strings.Split(p.TokenAuthMethods, ",") {
		m = strings.TrimSpace(m)
		switch m {
		case "client_secret_basic", "client_secret_post":
			confidential = true
		case "none":
		case "":
			continue
		default:
			return pinnedOAuthConfig{}, ErrProviderUnavailable
		}
		methods = append(methods, m)
	}
	if len(methods) != 0 && !confidential {
		return pinnedOAuthConfig{}, ErrProviderUnavailable
	}
	secret, err := s.decryptProviderSecret(p)
	if err != nil || !validOAuthClient(p.ClientID, secret) {
		return pinnedOAuthConfig{}, ErrProviderUnavailable
	}
	return pinnedOAuthConfig{
		pin: oauthPin{ProviderID: p.ID, ConfigHash: providerConfigHash(p)},
		provider: oauth.Provider{Issuer: p.Issuer, AuthorizationEndpoint: authorize, TokenEndpoint: token,
			TokenAuthMethods: methods, RequireIssuer: p.RequireIssuer, PKCEMethods: []string{"S256"}},
		creds: oauth.Credentials{ClientID: p.ClientID, ClientSecret: secret, RedirectURI: s.oauthRedirectURI(),
			Resource: endpoint, Scopes: strings.Fields(p.Scopes)},
	}, nil
}

// applyPinnedOAuth adopts the catalog credentials only while committing a
// successful grant. Locking the row for share keeps that configuration stable
// through the commit, without holding a lock during the token request.
func (s *Service) applyPinnedOAuth(tx *gorm.DB, c *connection, cfg pinnedOAuthConfig, updates map[string]any) error {
	if c.Provider == nil || *c.Provider != cfg.pin.ProviderID {
		return ErrConflict
	}
	if _, err := loadPinnedProvider(tx.Clauses(clause.Locking{Strength: "SHARE"}), cfg.pin); err != nil {
		return err
	}
	sealed, err := s.sealOAuth(*c, "secret", cfg.creds.ClientSecret)
	if err != nil {
		return err
	}
	c.Endpoint, c.OAuthIssuer, c.OAuthClientID, c.OAuthSecretCipher = cfg.creds.Resource, cfg.provider.Issuer, cfg.creds.ClientID, sealed
	updates["endpoint"], updates["oauth_issuer"] = c.Endpoint, c.OAuthIssuer
	updates["oauth_client_id"], updates["oauth_secret_cipher"] = c.OAuthClientID, c.OAuthSecretCipher
	return nil
}
