package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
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
	secret, err := svc.cipher.Encrypt("super-secret-provider-value", providerAAD(p.ID))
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
	secret, err := svc.cipher.Encrypt("fixture-provider-secret", providerAAD(unconfigured.ID))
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
	if _, err := svc.cipher.Decrypt(secret, providerAAD(other.ID)); err == nil {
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
	sealed, err := svc.cipher.Encrypt(secret, providerAAD(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	other := providerBySlug(t, svc, "asana")
	if _, err := svc.cipher.Decrypt(sealed, providerAAD(other.ID)); err == nil {
		t.Fatal("cross-provider ciphertext must fail to decrypt")
	}
	if got, err := svc.cipher.Decrypt(sealed, providerAAD(p.ID)); got != secret || err != nil {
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