package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/oauth2"
	"gorm.io/gorm"

	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
	"github.com/luo303/mindos/backend/internal/platform/oauth"
)

const (
	authBearer   = "bearer"
	authOAuth    = "oauth"
	oauthPurpose = "mcp_authorize"
)

var (
	ErrOAuthDisabled       = errors.New("MCP OAuth is not configured")
	ErrOAuthRequired       = errors.New("MCP OAuth authorization is required")
	ErrInvalidOAuthConfig  = errors.New("invalid MCP OAuth client configuration")
	ErrOAuthIssuerRequired = errors.New("MCP OAuth server does not advertise authorization response issuer validation")
	errOAuthCallbackIssuer = fmt.Errorf("%w: MCP OAuth callback issuer is missing or mismatched", oauth.ErrState)
)

type oauthService struct {
	client        *oauth.Client
	store         *oauth.Store
	origin        string
	verifySession func(context.Context, *gorm.DB, int64, int64) error
}

func (s *Service) WithOAuth(client *oauth.Client, store *oauth.Store, origin string, verifySession func(context.Context, *gorm.DB, int64, int64) error) *Service {
	if origin != "" {
		s.oauth = &oauthService{client: client, store: store, origin: origin, verifySession: verifySession}
	}
	return s
}

func validOAuthClient(clientID, secret string) bool {
	return strings.TrimSpace(clientID) != "" && len(clientID) <= 2048 && len(secret) <= 4096 &&
		utf8.ValidString(clientID) && utf8.ValidString(secret) &&
		!strings.ContainsFunc(clientID, unicode.IsControl) && !strings.ContainsFunc(secret, unicode.IsControl)
}

func validOAuthConfig(clientID, issuer, secret string) bool {
	if !validOAuthClient(clientID, secret) {
		return false
	}
	if issuer == "" {
		return secret == ""
	}
	_, err := platformmcp.NormalizeEndpoint(issuer)
	return err == nil && issuer == strings.TrimSpace(issuer)
}

func (s *Service) updateOAuthConnection(current, next connection, in UpdateInput, endpointChanged bool) (connection, bool, error) {
	if s.oauth == nil {
		return connection{}, false, ErrOAuthDisabled
	}
	if in.BearerToken != nil && *in.BearerToken != "" {
		return connection{}, false, ErrInvalidOAuthConfig
	}
	next.BearerCipher = nil
	if in.OAuthClientID != nil {
		next.OAuthClientID = *in.OAuthClientID
	}
	if in.OAuthIssuer != nil {
		next.OAuthIssuer = *in.OAuthIssuer
	}
	changedClient := current.OAuthClientID != next.OAuthClientID || current.OAuthIssuer != next.OAuthIssuer
	secret, err := s.openOAuth(current, "secret", current.OAuthSecretCipher)
	if err != nil && in.OAuthClientSecret == nil {
		return connection{}, false, err
	}
	nextSecret := secret
	if in.OAuthClientSecret != nil {
		nextSecret = *in.OAuthClientSecret
	} else if len(current.OAuthSecretCipher) != 0 && changedClient {
		return connection{}, false, ErrInvalidOAuthConfig
	}
	if !validOAuthConfig(next.OAuthClientID, next.OAuthIssuer, nextSecret) {
		return connection{}, false, ErrInvalidOAuthConfig
	}
	changedSecret := secret != nextSecret || err != nil
	if changedSecret {
		next.OAuthSecretCipher, err = s.sealOAuth(current, "secret", nextSecret)
		if err != nil {
			return connection{}, false, err
		}
	}
	clearCatalog := endpointChanged || changedClient || changedSecret || current.AuthMode != authOAuth
	if clearCatalog {
		next.OAuthGrantCipher, next.OAuthRefreshUntil = nil, nil
		next.Enabled = false
	}
	if next.Enabled && len(next.OAuthGrantCipher) == 0 {
		return connection{}, false, ErrOAuthRequired
	}
	if clearCatalog || current.Enabled != next.Enabled {
		next.Version++
	}
	return next, clearCatalog, nil
}

func oauthAAD(c connection, kind string) []byte {
	return fmt.Appendf(nil, "mindos:mcp-oauth:%s:%d:%d", kind, c.OwnerID, c.ID)
}

func (s *Service) sealOAuth(c connection, kind, value string) ([]byte, error) {
	if value == "" {
		return nil, nil
	}
	sealed, err := s.cipher.Encrypt(value, oauthAAD(c, kind))
	if err != nil {
		return nil, ErrCredential
	}
	return sealed, nil
}

func (s *Service) openOAuth(c connection, kind string, sealed []byte) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	value, err := s.cipher.Decrypt(sealed, oauthAAD(c, kind))
	if err != nil {
		return "", ErrCredential
	}
	return value, nil
}

type oauthFlow struct {
	ConnectionID int64
	Version      int64
	Endpoint     string
	RedirectURI  string
	Provider     oauth.Provider
	Verifier     string
	Pin          *oauthPin `json:",omitempty"`
}

type oauthGrant struct {
	oauth.Tokens
	Provider oauth.Provider
}

func oauthBinding(owner, session int64) string {
	return fmt.Sprintf("%d:%d", owner, session)
}

func (s *Service) oauthRedirectURI() string {
	return s.oauth.origin + "/api/v1/mcp/oauth/callback"
}

func (s *Service) oauthCredentials(c connection) (oauth.Credentials, error) {
	secret, err := s.openOAuth(c, "secret", c.OAuthSecretCipher)
	if err != nil {
		return oauth.Credentials{}, err
	}
	return oauth.Credentials{ClientID: c.OAuthClientID, ClientSecret: secret, Resource: c.Endpoint,
		RedirectURI: s.oauthRedirectURI()}, nil
}

func (s *Service) checkOAuthActor(owner, session int64) error {
	if err := s.checkOwner(owner); err != nil {
		return err
	}
	if s.oauth == nil {
		return ErrOAuthDisabled
	}
	if session <= 0 {
		return oauth.ErrState
	}
	return nil
}

func (s *Service) BeginOAuth(ctx context.Context, owner, session, id int64) (string, error) {
	if err := s.checkOAuthActor(owner, session); err != nil {
		return "", err
	}
	c, err := findConnection(s.db.WithContext(ctx), owner, id)
	if err != nil {
		return "", err
	}
	if c.AuthMode != authOAuth {
		return "", ErrInvalidOAuthConfig
	}
	if c.Provider != nil {
		p, err := loadProviderByID(s.db.WithContext(ctx), *c.Provider)
		if err != nil {
			return "", err
		}
		cfg, err := s.preparePinnedOAuth(p)
		if err != nil {
			return "", err
		}
		return s.startOAuth(ctx, c, session, cfg.provider, cfg.creds, &cfg.pin)
	}
	release, err := s.refreshes.acquire(ctx, owner, 1)
	if err != nil {
		return "", err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	provider, scopes, err := s.oauth.client.DiscoverMCP(ctx, c.Endpoint, c.OAuthIssuer)
	if err != nil {
		return "", errors.Join(err, ctx.Err())
	}
	if !provider.RequireIssuer {
		return "", ErrOAuthIssuerRequired
	}
	// The browser navigates to this URL. Apply the same scheme, port, and
	// literal-address checks without dropping its provider-specific query.
	authorizationEndpoint, err := url.Parse(provider.AuthorizationEndpoint)
	if err != nil {
		return "", oauth.ErrDiscovery
	}
	authorizationEndpoint.RawQuery, authorizationEndpoint.ForceQuery = "", false
	if _, err := platformmcp.NormalizeEndpoint(authorizationEndpoint.String()); err != nil {
		return "", oauth.ErrDiscovery
	}
	creds, err := s.oauthCredentials(c)
	if err != nil {
		return "", err
	}
	creds.Scopes = scopes
	return s.startOAuth(ctx, c, session, provider, creds, nil)
}

func (s *Service) startOAuth(ctx context.Context, c connection, session int64, provider oauth.Provider, creds oauth.Credentials, pin *oauthPin) (string, error) {
	if c.AuthMode != authOAuth {
		return "", ErrInvalidOAuthConfig
	}
	flow := oauthFlow{ConnectionID: c.ID, Version: c.Version, Endpoint: c.Endpoint, RedirectURI: creds.RedirectURI,
		Provider: provider, Verifier: oauth2.GenerateVerifier(), Pin: pin}
	state, err := s.oauth.store.Save(ctx, oauthPurpose, oauthBinding(c.OwnerID, session), flow)
	if err != nil {
		return "", err
	}
	return oauth.AuthorizationURL(provider, creds, state, flow.Verifier)
}

// CompleteOAuth returns the authorized connection ID for a built-in flow, or
// zero for a custom connection. The callback uses it to target catalog refresh.
func (s *Service) CompleteOAuth(ctx context.Context, owner, session int64, state, code, issuer string) (int64, error) {
	if err := s.checkOAuthActor(owner, session); err != nil {
		return 0, err
	}
	var flow oauthFlow
	if err := s.oauth.store.Take(ctx, oauthPurpose, oauthBinding(owner, session), state, &flow); err != nil {
		return 0, err
	}
	if (issuer != "" && issuer != flow.Provider.Issuer) ||
		(issuer == "" && (flow.Pin == nil || flow.Provider.RequireIssuer)) {
		return 0, errOAuthCallbackIssuer
	}
	db := s.db.WithContext(ctx)
	c, err := findConnection(db, owner, flow.ConnectionID)
	if err != nil {
		return 0, err
	}
	if c.AuthMode != authOAuth || c.Version != flow.Version || c.Endpoint != flow.Endpoint {
		return 0, ErrConflict
	}
	var creds oauth.Credentials
	var pinned *pinnedOAuthConfig
	if flow.Pin != nil {
		if c.Provider == nil || *c.Provider != flow.Pin.ProviderID {
			return 0, ErrConflict
		}
		p, err := loadPinnedProvider(db, *flow.Pin)
		if err != nil {
			return 0, err
		}
		cfg, err := s.preparePinnedOAuth(p)
		if err != nil {
			return 0, err
		}
		pinned, creds = &cfg, cfg.creds
	} else {
		if c.Provider != nil || (c.OAuthIssuer != "" && c.OAuthIssuer != flow.Provider.Issuer) {
			return 0, ErrConflict
		}
		creds, err = s.oauthCredentials(c)
		if err != nil {
			return 0, err
		}
	}
	if creds.RedirectURI != flow.RedirectURI {
		return 0, ErrConflict
	}
	tokens, err := s.oauth.client.Exchange(ctx, flow.Provider, creds, code, flow.Verifier)
	if err != nil {
		return 0, err
	}
	sealed, err := s.sealGrant(c, oauthGrant{Tokens: tokens, Provider: flow.Provider})
	if err != nil {
		return 0, err
	}
	view, err := s.replaceOAuthGrant(ctx, owner, c.ID, c.Version, nil, sealed, session, pinned)
	if err != nil || pinned == nil {
		return 0, err
	}
	return view.ID, nil
}

func (s *Service) DisconnectOAuth(ctx context.Context, owner, id int64) (ConnectionView, error) {
	if err := s.checkOwner(owner); err != nil {
		return ConnectionView{}, err
	}
	return s.replaceOAuthGrant(ctx, owner, id, 0, nil, nil, 0, nil)
}

func (s *Service) replaceOAuthGrant(ctx context.Context, owner, id, version int64, previous, next []byte, session int64, pinned *pinnedOAuthConfig) (ConnectionView, error) {
	var view ConnectionView
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if session != 0 {
			if err := s.oauth.verifySession(ctx, tx, owner, session); err != nil {
				return err
			}
		}
		c, err := findConnection(lockRow(tx), owner, id)
		if err != nil {
			return err
		}
		if c.AuthMode != authOAuth || (version != 0 && c.Version != version) ||
			(previous != nil && !bytes.Equal(c.OAuthGrantCipher, previous)) {
			return ErrConflict
		}
		updates := map[string]any{"oauth_grant_cipher": next, "oauth_refresh_until": nil, "enabled": false, "version": c.Version + 1}
		if pinned != nil {
			if err := s.applyPinnedOAuth(tx, &c, *pinned, updates); err != nil {
				return err
			}
		}
		if err := tx.Where("owner_id = ? AND connection_id = ?", owner, id).Delete(&tool{}).Error; err != nil {
			return storageError("clear MCP OAuth catalog", err)
		}
		err = checkUpdate("replace MCP OAuth grant", tx.Model(&connection{}).Where("owner_id = ? AND id = ?", owner, id).Updates(updates))
		if err == nil {
			c.OAuthGrantCipher, c.Enabled, c.Version = next, false, c.Version+1
			view = c.view(nil)
		}
		return err
	})
	return view, err
}

func (s *Service) sealGrant(c connection, grant oauthGrant) ([]byte, error) {
	if grant.AccessToken == "" || validateToken(grant.AccessToken) != nil || len(grant.RefreshToken) > 16<<10 {
		return nil, ErrCredential
	}
	grant.IDToken = ""
	raw, err := json.Marshal(grant)
	if err != nil {
		return nil, ErrCredential
	}
	return s.sealOAuth(c, "grant", string(raw))
}

func (s *Service) openGrant(c connection) (oauthGrant, error) {
	if len(c.OAuthGrantCipher) == 0 {
		return oauthGrant{}, ErrOAuthRequired
	}
	raw, err := s.openOAuth(c, "grant", c.OAuthGrantCipher)
	var grant oauthGrant
	if err != nil || json.Unmarshal([]byte(raw), &grant) != nil || grant.AccessToken == "" || validateToken(grant.AccessToken) != nil {
		return oauthGrant{}, ErrCredential
	}
	return grant, nil
}
