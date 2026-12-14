package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/auth"
)

func providerBySlug(t *testing.T, svc *Service, slug string) Provider {
	t.Helper()
	providers, err := svc.LoadProviders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range providers {
		if p.Slug == slug {
			return p
		}
	}
	t.Fatalf("provider %q not seeded", slug)
	return Provider{}
}

func TestProviderCatalogSeededAndSorted(t *testing.T) {
	svc, _, _, _ := setupMCP(t)
	providers, err := svc.LoadProviders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(providers) != 4 {
		t.Fatalf("seeded providers = %d, want 4", len(providers))
	}
	seen := make(map[string]bool)
	for i, p := range providers {
		if seen[p.Slug] {
			t.Fatalf("duplicate slug %q", p.Slug)
		}
		seen[p.Slug] = true
		if p.Name == "" || p.Endpoint == "" || p.AuthorizationEndpoint == "" || p.TokenEndpoint == "" {
			t.Fatalf("provider %d missing metadata: %+v", i, p)
		}
		if p.ClientID != "" || len(p.ClientSecretCipher) != 0 {
			t.Fatalf("seed provider %q must start without credentials: %+v", p.Slug, p)
		}
		if p.Enabled {
			t.Fatalf("seed provider %q must start disabled", p.Slug)
		}
		if p.Slug == "github" && (p.Issuer != "https://github.com/login/oauth" || p.RequireIssuer) {
			t.Fatalf("seeded GitHub issuer = %q, require_issuer = %v; want the issuer GitHub actually returns and a tolerant requirement", p.Issuer, p.RequireIssuer)
		}
		// Seed order in 0042 is github, notion, gitlab, asana (sort_order 0..3).
		want := []string{"github", "notion", "gitlab", "asana"}
		if p.Slug != want[i] {
			t.Fatalf("provider[%d] = %q, want ordered catalog %v", i, p.Slug, want)
		}
	}
}

func TestProviderViewNeverExposesCredentials(t *testing.T) {
	svc, db, _, _ := setupMCP(t)
	p := providerBySlug(t, svc, "github")

	// Configure the provider so the view would leak if it serialized secrets.
	secret, err := svc.cipher.Encrypt("super-secret-provider-value", ProviderAAD(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&Provider{}).Where("id = ?", p.ID).
		Updates(map[string]any{"client_id": "fixture-visible-client", "client_secret_cipher": secret, "enabled": true}).Error; err != nil {
		t.Fatal(err)
	}
	configured, err := resolveProvider(db, "github")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(configured.view())
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"fixture-visible-client", "super-secret-provider-value", "client_secret", "ClientSecret"} {
		if bytes.Contains(raw, []byte(leak)) {
			t.Fatalf("provider view leaked credential marker %q in %s", leak, raw)
		}
	}
	if view := configured.view(); view.DocsURL == "" || view.Name == "" || !view.Configured {
		t.Fatalf("view missing display fields or configured: %+v", view)
	}
}

func TestProviderConfigured(t *testing.T) {
	svc, db, _, _ := setupMCP(t)
	unconfigured := providerBySlug(t, svc, "github")
	if unconfigured.ID <= 0 {
		t.Fatalf("seeded provider has invalid id: %+v", unconfigured)
	}
	if view := unconfigured.view(); view.Configured || view.Enabled {
		t.Fatalf("unconfigured seed must not be connectable: %+v", view)
	}

	// Simulate deployment via mcp-provider set: enable + client_id + sealed secret.
	secret, err := svc.cipher.Encrypt("fixture-provider-secret", ProviderAAD(unconfigured.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&Provider{}).Where("id = ?", unconfigured.ID).
		Updates(map[string]any{"client_id": "fixture-client", "client_secret_cipher": secret, "enabled": true}).Error; err != nil {
		t.Fatal(err)
	}
	configured, err := resolveProvider(db, "github")
	if err != nil {
		t.Fatal(err)
	}
	if !configured.Enabled || !configured.configured() {
		t.Fatalf("configured provider should be connectable: %+v", configured)
	}
	if decrypted, err := svc.decryptProviderSecret(configured); err != nil || decrypted != "fixture-provider-secret" {
		t.Fatalf("provider secret round-trip = %q, err = %v", decrypted, err)
	}

	// A different provider AAD must not decrypt this ciphertext.
	other := providerBySlug(t, svc, "notion")
	if _, err := svc.cipher.Decrypt(secret, ProviderAAD(other.ID)); err == nil {
		t.Fatal("provider secret must be bound to its own AAD")
	}
	// A missing secret is not connectable even when enabled. Clear the
	// credentials a previous scenario installed (client_id + sealed secret),
	// leaving only the enabled flag flipped—otherwise configured() correctly
	// stays true and the assertion below would be testing the wrong thing.
	if err := db.Model(&Provider{}).Where("id = ?", unconfigured.ID).
		Updates(map[string]any{"client_id": "", "client_secret_cipher": nil, "enabled": true}).Error; err != nil {
		t.Fatal(err)
	}
	if configured, err := resolveProvider(db, "github"); err != nil || configured.configured() {
		t.Fatalf("enabled-but-secretless provider must not be connectable: %+v, err = %v", configured, err)
	}
}

func TestProviderCryptographyRoundTripAndIsolation(t *testing.T) {
	svc, _, _, _ := setupMCP(t)
	p := providerBySlug(t, svc, "gitlab")
	secret := "fixture-gitlab-secret"
	sealed, err := svc.cipher.Encrypt(secret, ProviderAAD(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	other := providerBySlug(t, svc, "asana")
	if _, err := svc.cipher.Decrypt(sealed, ProviderAAD(other.ID)); err == nil {
		t.Fatal("cross-provider ciphertext must fail to decrypt")
	}
	if got, err := svc.cipher.Decrypt(sealed, ProviderAAD(p.ID)); got != secret || err != nil {
		t.Fatalf("provider secret round-trip = %q, err = %v", got, err)
	}
}

func TestProviderEmptyCatalogWhenDisabled(t *testing.T) {
	svc, _, _, _ := setupMCP(t)
	svc.enabled = false
	providers, err := svc.LoadProviders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(providers) != 0 {
		t.Fatalf("disabled MCP must return empty providers, got %d", len(providers))
	}
}

func TestResolveProviderNotFoundAndErrors(t *testing.T) {
	svc, db, _, _ := setupMCP(t)
	if _, err := resolveProvider(db, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing provider = %v, want ErrNotFound", err)
	}
	if _, err := svc.LoadProviders(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// TestListProvidersReflectsCatalogState covers the T-02 list interface:
// sort order, disabled-state surfacing, and live reflection of deployment
// changes without a restart.
func TestListProvidersReflectsCatalogState(t *testing.T) {
	svc, db, _, _ := setupMCP(t)
	ctx := t.Context()

	// Disabled MCP surfaces ErrDisabled (handler maps it to MCP_DISABLED),
	// unlike LoadProviders which treats it as an empty catalog.
	svc.enabled = false
	if _, err := svc.ListProviders(ctx); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled MCP ListProviders = %v, want ErrDisabled", err)
	}
	svc.enabled = true

	views, err := svc.ListProviders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 4 {
		t.Fatalf("ListProviders = %d, want 4 seeded", len(views))
	}
	// Seed order in 0042 is github, notion, gitlab, asana (sort_order 0..3).
	wantOrder := []string{"github", "notion", "gitlab", "asana"}
	for i, v := range views {
		if v.Slug != wantOrder[i] {
			t.Fatalf("ListProviders[%d] = %q, want %q", i, v.Slug, wantOrder[i])
		}
		if v.Configured || v.Enabled {
			t.Fatalf("seed provider %q must start unconfigured: %+v", v.Slug, v)
		}
	}

	// Configure GitHub like a deployment would, then verify the list
	// reflects it on the next read (no restart).
	secret, err := svc.cipher.Encrypt("fixture-provider-secret", ProviderAAD(views[0].ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&Provider{}).Where("id = ?", views[0].ID).
		Updates(map[string]any{"client_id": "fixture-client", "client_secret_cipher": secret, "enabled": true}).Error; err != nil {
		t.Fatal(err)
	}
	refresh, err := svc.ListProviders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(refresh) != 4 || !refresh[0].Configured || !refresh[0].Enabled {
		t.Fatalf("list did not reflect configured provider: %+v", refresh)
	}
	for _, v := range refresh[1:] {
		if v.Configured || v.Enabled {
			t.Fatalf("unconfigured provider %q became configured: %+v", v.Slug, v)
		}
	}

	// The view must never leak credentials or the sealed secret.
	raw, err := json.Marshal(refresh)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"fixture-client", "fixture-provider-secret", "client_secret"} {
		if bytes.Contains(raw, []byte(leak)) {
			t.Fatalf("ListProviders leaked %q in %s", leak, raw)
		}
	}
}

// TestListProvidersHTTPContract validates the GET /mcp/providers response
// shape ({items, oauth_available}) and that an unconfigured catalog still
// lists all four seeded providers over HTTP, credentials included.
func TestListProvidersHTTPContract(t *testing.T) {
	svc, _, _, _ := setupMCP(t)
	engine := gin.New()
	h := NewHandler(svc)
	engine.GET("/mcp/providers", func(c *gin.Context) {
		auth.SetPrincipal(c, auth.Principal{UserID: 1})
		c.Next()
	}, h.ListProviders)

	res := httptest.NewRecorder()
	engine.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/mcp/providers", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("GET /mcp/providers status = %d, body = %s", res.Code, res.Body.String())
	}
	var envelope struct {
		Data struct {
			Items          []ProviderView `json:"items"`
			OAuthAvailable bool           `json:"oauth_available"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(envelope.Data.Items) != 4 {
		t.Fatalf("items = %d, want 4", len(envelope.Data.Items))
	}
	for _, v := range envelope.Data.Items {
		if v.Slug == "" || v.Name == "" {
			t.Fatalf("HTTP view missing display fields: %+v", v)
		}
	}
	if got := svc.oauth != nil; got != envelope.Data.OAuthAvailable {
		t.Fatalf("oauth_available = %t, want %t", envelope.Data.OAuthAvailable, got)
	}
	if strings.Contains(res.Body.String(), "fixture-client") || strings.Contains(res.Body.String(), "client_secret_cipher") {
		t.Fatalf("HTTP body leaked credentials: %s", res.Body.String())
	}
}
