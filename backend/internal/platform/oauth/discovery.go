package oauth

import (
	"context"
	"net/http"
	"slices"
	"strings"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

func validProvider(provider Provider, issuer string) bool {
	if provider.Issuer != issuer {
		return false
	}
	_, authErr := httpsURL(provider.AuthorizationEndpoint)
	_, tokenErr := httpsURL(provider.TokenEndpoint)
	return authErr == nil && tokenErr == nil
}

func (c *Client) DiscoverMCP(ctx context.Context, resource, expectedIssuer string) (Provider, []string, error) {
	u, err := httpsURL(resource)
	if err != nil {
		return Provider{}, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, resource, strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"MindOS","version":"1"}}}`))
	if err != nil {
		return Provider{}, nil, ErrDiscovery
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := c.HTTP.Do(req)
	var challenges []oauthex.Challenge
	if err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			challenges, _ = oauthex.ParseWWWAuthenticate(resp.Header.Values("WWW-Authenticate"))
		}
	}
	var scopes []string
	var locations []string
	for _, challenge := range challenges {
		if challenge.Scheme == "bearer" {
			if location := challenge.Params["resource_metadata"]; location != "" {
				locations = append(locations, location)
			}
			scopes = strings.Fields(challenge.Params["scope"])
			break
		}
	}
	root := u.Scheme + "://" + u.Host + "/.well-known/oauth-protected-resource"
	if path := strings.TrimRight(u.EscapedPath(), "/"); path != "" {
		locations = append(locations, root+path)
	}
	locations = append(locations, root)
	for _, location := range locations {
		if _, err := httpsURL(location); err != nil {
			continue
		}
		resourceMeta, err := oauthex.GetProtectedResourceMetadata(ctx, location, resource, c.HTTP)
		if err != nil || resourceMeta == nil || len(resourceMeta.AuthorizationServers) == 0 {
			continue
		}
		issuer := resourceMeta.AuthorizationServers[0]
		if expectedIssuer != "" {
			if !slices.Contains(resourceMeta.AuthorizationServers, expectedIssuer) {
				return Provider{}, nil, ErrDiscovery
			}
			issuer = expectedIssuer
		}
		if _, err := httpsURL(issuer); err != nil {
			return Provider{}, nil, ErrDiscovery
		}
		meta, err := sdkauth.GetAuthServerMetadata(ctx, issuer, c.HTTP)
		if err != nil || meta == nil {
			return Provider{}, nil, ErrDiscovery
		}
		provider := Provider{Issuer: meta.Issuer, AuthorizationEndpoint: meta.AuthorizationEndpoint,
			TokenEndpoint: meta.TokenEndpoint, TokenAuthMethods: meta.TokenEndpointAuthMethodsSupported,
			PKCEMethods: meta.CodeChallengeMethodsSupported, RequireIssuer: meta.AuthorizationResponseIssParameterSupported}
		if !validProvider(provider, issuer) || !slices.Contains(provider.PKCEMethods, "S256") {
			return Provider{}, nil, ErrDiscovery
		}
		if len(scopes) == 0 {
			scopes = resourceMeta.ScopesSupported
		}
		if slices.Contains(meta.ScopesSupported, "offline_access") && !slices.Contains(scopes, "offline_access") {
			scopes = append(scopes, "offline_access")
		}
		return provider, scopes, nil
	}
	return Provider{}, nil, ErrDiscovery
}
