// Package oauth implements protocol operations shared by GitHub login and MCP authorization.
package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

const maxBody = 1 << 20

var (
	ErrDiscovery    = errors.New("OAuth discovery failed")
	ErrExchange     = errors.New("OAuth token request failed")
	ErrInvalidGrant = errors.New("OAuth grant is no longer valid")
	ErrClient       = errors.New("OAuth client registration is incompatible")
	ErrState        = errors.New("OAuth state is invalid or expired")
)

type Client struct{ HTTP *http.Client }

type Provider struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	TokenAuthMethods      []string `json:"token_endpoint_auth_methods_supported"`
	PKCEMethods           []string `json:"code_challenge_methods_supported"`
	RequireIssuer         bool     `json:"authorization_response_iss_parameter_supported"`
}

type Credentials struct {
	ClientID     string
	ClientSecret string
	RedirectURI  string
	Resource     string
	Scopes       []string
}

type Tokens struct {
	AccessToken  string
	RefreshToken string
	IDToken      string
	Expiry       time.Time
}

func httpsURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 4096 || u.Scheme != "https" || u.Hostname() == "" ||
		u.User != nil || strings.Contains(raw, "#") || u.Opaque != "" {
		return nil, ErrDiscovery
	}
	return u, nil
}

func AuthorizationURL(provider Provider, creds Credentials, state, verifier string) (string, error) {
	endpoint, err := httpsURL(provider.AuthorizationEndpoint)
	if err != nil {
		return "", err
	}
	query, err := url.ParseQuery(endpoint.RawQuery)
	if err != nil {
		return "", ErrDiscovery
	}
	for _, param := range []string{"state", "redirect_uri", "response_type", "response_mode", "client_id", "scope", "resource",
		"code_challenge", "code_challenge_method", "nonce", "request", "request_uri"} {
		if query.Has(param) {
			return "", ErrDiscovery
		}
	}
	if _, err := authMethod(provider, creds); err != nil {
		return "", err
	}
	if creds.RedirectURI == "" || state == "" || verifier == "" ||
		len(provider.PKCEMethods) > 0 && !slices.Contains(provider.PKCEMethods, "S256") {
		return "", ErrClient
	}
	config := oauth2.Config{ClientID: creds.ClientID, RedirectURL: creds.RedirectURI, Scopes: creds.Scopes,
		Endpoint: oauth2.Endpoint{AuthURL: provider.AuthorizationEndpoint}}
	options := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if creds.Resource != "" {
		options = append(options, oauth2.SetAuthURLParam("resource", creds.Resource))
	}
	return config.AuthCodeURL(state, options...), nil
}

func (c *Client) Exchange(ctx context.Context, provider Provider, creds Credentials, code, verifier string) (Tokens, error) {
	if len(code) == 0 || len(code) > 8192 || verifier == "" {
		return Tokens{}, ErrInvalidGrant
	}
	return c.token(ctx, provider, creds, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {creds.RedirectURI},
	})
}

func (c *Client) Refresh(ctx context.Context, provider Provider, creds Credentials, refresh string) (Tokens, error) {
	if refresh == "" {
		return Tokens{}, ErrInvalidGrant
	}
	tokens, err := c.token(ctx, provider, creds, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
	if err == nil && tokens.RefreshToken == "" {
		tokens.RefreshToken = refresh
	}
	return tokens, err
}

func authMethod(provider Provider, creds Credentials) (string, error) {
	if creds.ClientID == "" {
		return "", ErrClient
	}
	methods := provider.TokenAuthMethods
	// GitHub omits this metadata field and documents client credentials as form parameters.
	if len(methods) == 0 && provider.Issuer == "https://github.com/login/oauth" &&
		provider.TokenEndpoint == "https://github.com/login/oauth/access_token" {
		methods = []string{"client_secret_post"}
	}
	if creds.ClientSecret == "" {
		if len(methods) == 0 || slices.Contains(methods, "none") {
			return "none", nil
		}
	} else {
		if len(methods) == 0 || slices.Contains(methods, "client_secret_basic") {
			return "client_secret_basic", nil
		}
		if slices.Contains(methods, "client_secret_post") {
			return "client_secret_post", nil
		}
	}
	return "", ErrClient
}

func (c *Client) token(ctx context.Context, provider Provider, creds Credentials, fields url.Values) (Tokens, error) {
	if _, err := httpsURL(provider.TokenEndpoint); err != nil {
		return Tokens{}, err
	}
	method, err := authMethod(provider, creds)
	if err != nil {
		return Tokens{}, err
	}
	if creds.Resource != "" {
		fields.Set("resource", creds.Resource)
	}
	if method != "client_secret_basic" {
		fields.Set("client_id", creds.ClientID)
	}
	if method == "client_secret_post" {
		fields.Set("client_secret", creds.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.TokenEndpoint, strings.NewReader(fields.Encode()))
	if err != nil {
		return Tokens{}, ErrExchange
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if method == "client_secret_basic" {
		req.SetBasicAuth(url.QueryEscape(creds.ClientID), url.QueryEscape(creds.ClientSecret))
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Tokens{}, ErrExchange
	}
	defer resp.Body.Close()
	var result struct {
		Error        string      `json:"error"`
		AccessToken  string      `json:"access_token"`
		RefreshToken string      `json:"refresh_token"`
		IDToken      string      `json:"id_token"`
		TokenType    string      `json:"token_type"`
		ExpiresIn    json.Number `json:"expires_in"`
	}
	if err := decodeBody(resp.Body, &result); err != nil {
		return Tokens{}, ErrExchange
	}
	if result.Error == "invalid_grant" {
		return Tokens{}, ErrInvalidGrant
	}
	if result.Error != "" || resp.StatusCode != http.StatusOK || result.AccessToken == "" ||
		!strings.EqualFold(result.TokenType, "Bearer") {
		return Tokens{}, ErrExchange
	}
	tokens := Tokens{AccessToken: result.AccessToken, RefreshToken: result.RefreshToken, IDToken: result.IDToken}
	if result.ExpiresIn != "" {
		seconds, err := result.ExpiresIn.Int64()
		if err != nil || seconds < 0 || seconds > int64((1<<63-1)/time.Second) {
			return Tokens{}, ErrExchange
		}
		tokens.Expiry = time.Now().Add(time.Duration(seconds) * time.Second)
	}
	return tokens, nil
}

func decodeBody(reader io.Reader, result any) error {
	body, err := io.ReadAll(io.LimitReader(reader, maxBody+1))
	if err != nil || len(body) > maxBody {
		return ErrExchange
	}
	return json.Unmarshal(body, result)
}
