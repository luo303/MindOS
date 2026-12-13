package providercli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"regexp"
	"strings"

	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/mcp"
	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
)

// slugRe mirrors the mcp_providers.slug CHECK constraint. The length half is
// enforced separately so the error message can name the field.
var slugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// setFlags is one set invocation's parsed arguments. The *Set booleans come
// from flag.Visit so the command can tell "flag not given" from "given empty".
type setFlags struct {
	name                  string
	description           string
	docsURL               string
	endpoint              string
	authorizationEndpoint string
	tokenEndpoint         string
	tokenAuthMethods      string
	scopes                string
	issuer                string
	requireIssuer         bool
	sortOrder             int
	sortOrderSet          bool
	clientID              string
	clientIDSet           bool
	clientSecret          string
	clientSecretSet       bool
}

// runSet updates an existing provider row in place. It never inserts: adding
// a brand-new provider is a direct INSERT against mcp_providers (see usage).
func runSet(ctx context.Context, o Options, args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New("usage: mcp-provider set <slug> [flags]")
	}
	slug := args[0]
	if !slugRe.MatchString(slug) || len(slug) > 64 {
		return fmt.Errorf("invalid slug %q: expects ^[a-z0-9]+(-[a-z0-9]+)*$ and at most 64 bytes", slug)
	}

	fs := newFlagSet("set", o)
	var (
		name                  = fs.String("name", "", "user-visible name (1-200 bytes)")
		description           = fs.String("description", "", "one-line description (<= 1024 bytes)")
		docsURL               = fs.String("docs-url", "", "official docs URL (<= 2048 bytes)")
		endpoint              = fs.String("endpoint", "", "MCP endpoint (public HTTPS)")
		authorizationEndpoint = fs.String("authorization-endpoint", "", "fixed OAuth authorization endpoint (public HTTPS)")
		tokenEndpoint         = fs.String("token-endpoint", "", "fixed OAuth token endpoint (public HTTPS)")
		tokenAuthMethods      = fs.String("token-auth-methods", "", "client auth methods, comma separated (<= 256 bytes)")
		scopes                = fs.String("scopes", "", "space-separated authorization scopes")
		issuer                = fs.String("issuer", "", "authorization server issuer (<= 2048 bytes)")
		requireIssuer         = fs.Bool("require-issuer", false, "require and validate iss in callback (RFC 9207)")
		sortOrder             = fs.Int("sort-order", 0, "display order in the settings table")
		clientID              = fs.String("client-id", "", "OAuth client id (plaintext, <= 2048 bytes)")
		clientSecret          = fs.String("client-secret", "", "OAuth client secret (encrypted before storage)")
	)
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("set: unexpected extra arguments %v", fs.Args())
	}

	var f setFlags
	f.name, f.description, f.docsURL = *name, *description, *docsURL
	f.endpoint, f.authorizationEndpoint, f.tokenEndpoint = *endpoint, *authorizationEndpoint, *tokenEndpoint
	f.tokenAuthMethods, f.scopes, f.issuer = *tokenAuthMethods, *scopes, *issuer
	f.requireIssuer, f.sortOrder = *requireIssuer, *sortOrder
	f.clientID, f.clientSecret = *clientID, *clientSecret
	fs.Visit(func(fl *flag.Flag) {
		switch fl.Name {
		case "sort-order":
			f.sortOrderSet = true
		case "client-id":
			f.clientIDSet = true
		case "client-secret":
			f.clientSecretSet = true
		}
	})

	row, err := loadProvider(ctx, o.DB, slug)
	if err != nil {
		return fmt.Errorf("set %s: %w", slug, err)
	}
	updates, err := buildSetUpdates(o, row, f)
	if err != nil {
		return fmt.Errorf("set %s: %w", slug, err)
	}
	if len(updates) == 0 {
		return fmt.Errorf("set %s: nothing to change (no recognized flags)", slug)
	}
	if err := o.DB.WithContext(ctx).Model(&row).Updates(updates).Error; err != nil {
		return fmt.Errorf("set %s: %w", slug, err)
	}
	fmt.Fprintf(o.Stdout, "set %s: ok\n", slug)
	return nil
}

// buildSetUpdates merges the requested fields onto current row, validates the
// resulting state, and returns the gorm updates map. It returns an empty map
// when nothing was changed. A nil client_secret_cipher entry clears the
// stored secret (the seeding path back to credential-free).
func buildSetUpdates(o Options, row mcp.Provider, f setFlags) (map[string]interface{}, error) {
	updates := make(map[string]interface{})
	put := func(column string, value interface{}) { updates[column] = value }

	if f.name != "" {
		if len(f.name) > 200 {
			return nil, errors.New("--name must be at most 200 bytes")
		}
		row.Name = f.name
		put("name", f.name)
	}
	if f.description != "" {
		if len(f.description) > 1024 {
			return nil, errors.New("--description must be at most 1024 bytes")
		}
		put("description", f.description)
	}
	if f.docsURL != "" {
		if len(f.docsURL) > 2048 {
			return nil, errors.New("--docs-url must be at most 2048 bytes")
		}
		put("docs_url", f.docsURL)
	}
	if f.endpoint != "" {
		norm, err := normalize("--endpoint", f.endpoint)
		if err != nil {
			return nil, err
		}
		row.Endpoint = norm
		put("endpoint", norm)
	}
	if f.authorizationEndpoint != "" {
		norm, err := normalize("--authorization-endpoint", f.authorizationEndpoint)
		if err != nil {
			return nil, err
		}
		row.AuthorizationEndpoint = norm
		put("authorization_endpoint", norm)
	}
	if f.tokenEndpoint != "" {
		norm, err := normalize("--token-endpoint", f.tokenEndpoint)
		if err != nil {
			return nil, err
		}
		row.TokenEndpoint = norm
		put("token_endpoint", norm)
	}
	if f.tokenAuthMethods != "" {
		if len(f.tokenAuthMethods) > 256 {
			return nil, errors.New("--token-auth-methods must be at most 256 bytes")
		}
		for _, m := range strings.Split(f.tokenAuthMethods, ",") {
			switch strings.TrimSpace(m) {
			case "client_secret_post", "client_secret_basic", "none", "":
			default:
				return nil, fmt.Errorf("unsupported token auth method %q (client_secret_post|client_secret_basic|none)", m)
			}
		}
		put("token_auth_methods", f.tokenAuthMethods)
	}
	if f.scopes != "" {
		put("scopes", f.scopes)
	}
	if f.issuer != "" {
		if len(f.issuer) > 2048 {
			return nil, errors.New("--issuer must be at most 2048 bytes")
		}
		put("issuer", f.issuer)
	}
	if f.sortOrderSet {
		row.SortOrder = f.sortOrder
		put("sort_order", f.sortOrder)
	}

	// Client id + secret are one atomic unit: the table CHECK requires
	// (client_id='') =(client_secret_cipher IS NULL), so you can't add just one.
	// flag.Visit makes "given empty" distinct from "not given": both empty
	// clears the credential back to the seed state.
	switch {
	case f.clientIDSet || f.clientSecretSet:
		if !(f.clientIDSet && f.clientSecretSet) {
			return nil, errors.New("--client-id and --client-secret must be set together or cleared together")
		}
		if f.clientID == "" && f.clientSecret == "" {
			// Explicit clear: back to the migration-0042 seed state.
			put("client_id", "")
			put("client_secret_cipher", nil)
			row.ClientID, row.ClientSecretCipher = "", nil
			break
		}
		if f.clientID == "" || f.clientSecret == "" {
			return nil, errors.New("--client-id and --client-secret must be set together or cleared together")
		}
		if len(f.clientID) > 2048 {
			return nil, errors.New("--client-id must be at most 2048 bytes")
		}
		if len(f.clientSecret) > 2048 {
			return nil, errors.New("--client-secret must be at most 2048 bytes")
		}
		if o.Cipher == nil {
			return nil, errors.New("no cipher configured; this is a programming error in the mcp-provider main")
		}
		blob, err := o.Cipher.Encrypt(f.clientSecret, mcp.ProviderAAD(row.ID))
		if err != nil {
			return nil, fmt.Errorf("encrypt client secret: %w", err)
		}
		put("client_id", f.clientID)
		put("client_secret_cipher", blob)
		row.ClientID, row.ClientSecretCipher = f.clientID, blob
	}

	if row.Name == "" {
		// The schema requires a non-empty name; a set that emptied it would write
		// a row the server can still read but that violates the intent.
		return nil, errors.New("name must not be empty (pass --name)")
	}
	return updates, nil
}

// normalize runs a provider endpoint through the server's HTTPS/public check.
// Empty is never accepted here — clearing an endpoint is impossible on this
// schema anyway (all three are NOT NULL non-empty).
func normalize(flagName, raw string) (string, error) {
	norm, err := platformmcp.NormalizeEndpoint(raw)
	if err != nil {
		return "", fmt.Errorf("%s: %w", flagName, endpointError(err))
	}
	return norm, nil
}

// endpointError turns the transport's sentinel errors into actionable text.
func endpointError(err error) error {
	switch {
	case errors.Is(err, platformmcp.ErrInvalidEndpoint):
		return errors.New("invalid endpoint: must be an https URL with a host and no query/fragment (port 443 only)")
	case errors.Is(err, platformmcp.ErrDestinationBlocked):
		return errors.New("endpoint must be a public host: localhost, private and reserved ranges are blocked")
	default:
		return err
	}
}

// loadProvider fetches one row by slug. set/delete refuse unknown slugs with a
// friendly error instead of silently updating zero rows.
func loadProvider(ctx context.Context, db *gorm.DB, slug string) (mcp.Provider, error) {
	var row mcp.Provider
	err := db.WithContext(ctx).Where("slug = ?", slug).Take(&row).Error
	switch {
	case err == nil:
		return row, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return mcp.Provider{}, fmt.Errorf("no provider with slug %q (use list to see seeded slugs)", slug)
	default:
		return mcp.Provider{}, err
	}
}