package mcp

import (
	"context"
	"errors"
	"time"

	"github.com/luo303/mindos/backend/internal/platform/oauth"
)

const oauthRefreshLease = 30 * time.Second

func (s *Service) connectionToken(ctx context.Context, c connection) (string, error) {
	if c.AuthMode != authOAuth {
		return s.bearerToken(c)
	}
	return s.oauthToken(ctx, c, "")
}

func (s *Service) oauthToken(ctx context.Context, c connection, rejectedToken string) (string, error) {
	if s.oauth == nil {
		return "", ErrOAuthDisabled
	}
	startVersion := c.Version
	for {
		grant, err := s.openGrant(c)
		if err != nil {
			return "", err
		}
		if grant.AccessToken != rejectedToken && (grant.Expiry.IsZero() || grant.Expiry.After(time.Now())) {
			return grant.AccessToken, nil
		}
		if grant.RefreshToken == "" {
			if _, err := s.replaceOAuthGrant(ctx, c.OwnerID, c.ID, c.Version, c.OAuthGrantCipher, nil, 0, nil); err != nil {
				return "", err
			}
			return "", ErrOAuthRequired
		}
		lease := time.Now().UTC().Truncate(time.Microsecond).Add(oauthRefreshLease)
		claim := s.db.WithContext(ctx).Model(&connection{}).
			Where("owner_id = ? AND id = ? AND version = ? AND oauth_grant_cipher = ?", c.OwnerID, c.ID, c.Version, c.OAuthGrantCipher).
			Where("oauth_refresh_until IS NULL OR oauth_refresh_until <= now()").
			UpdateColumn("oauth_refresh_until", lease)
		if claim.Error != nil {
			return "", storageError("claim MCP OAuth refresh", claim.Error)
		}
		if claim.RowsAffected == 1 {
			return s.refreshOAuthToken(ctx, c, grant, lease)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		c, err = findConnection(s.db.WithContext(ctx), c.OwnerID, c.ID)
		if err != nil {
			return "", err
		}
		if c.Version != startVersion {
			return "", ErrConflict
		}
	}
}

func (s *Service) refreshOAuthToken(ctx context.Context, c connection, grant oauthGrant, lease time.Time) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	// Refresh HTTP stays outside the transaction. Carry the lease into a short
	// independent write so cancellation cannot discard a rotated refresh token.
	creds, err := s.oauthCredentials(c)
	var tokens oauth.Tokens
	if err == nil {
		tokens, err = s.oauth.client.Refresh(ctx, grant.Provider, creds, grant.RefreshToken)
	}
	persist, finish := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer finish()
	query := s.db.WithContext(persist).Model(&connection{}).
		Where("owner_id = ? AND id = ? AND oauth_grant_cipher = ? AND oauth_refresh_until = ?", c.OwnerID, c.ID, c.OAuthGrantCipher, lease)
	if errors.Is(err, oauth.ErrInvalidGrant) {
		if _, persistErr := s.replaceOAuthGrant(persist, c.OwnerID, c.ID, c.Version, c.OAuthGrantCipher, nil, 0, nil); persistErr != nil {
			return "", persistErr
		}
		return "", ErrOAuthRequired
	}
	if err != nil {
		// Keep the lease after an inconclusive response. A concurrent waiter
		// cannot immediately submit a token that the server may have rotated.
		return "", err
	}
	sealed, err := s.sealGrant(c, oauthGrant{Tokens: tokens, Provider: grant.Provider})
	if err != nil {
		return "", err
	}
	err = checkUpdate("persist MCP OAuth refresh", query.Updates(map[string]any{"oauth_grant_cipher": sealed, "oauth_refresh_until": nil}))
	if err != nil {
		return "", err
	}
	return tokens.AccessToken, nil
}
