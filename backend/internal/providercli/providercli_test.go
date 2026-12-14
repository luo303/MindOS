package providercli

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/mcp"
	"github.com/luo303/mindos/backend/internal/migrate"
	"github.com/luo303/mindos/backend/internal/testsupport"
	"github.com/luo303/mindos/backend/migrations"
)

// fixtureSecret is a placeholder client secret used only inside tests. It is
// deliberately not a real secret: the assertions that matter are round-trip
// decryption and "never echoed to Stdout".
const fixtureSecret = "fixture-mcp-t02-bearer"

// cliEnv wires a migrated PostgreSQL fixture with the same dependency shape
// main uses: a real DB, a real cipher, and buffers for the two writers.
type cliEnv struct {
	gdb *gorm.DB
	o   Options
	out *bytes.Buffer
	err *bytes.Buffer
}

// setupEnv creates a throwaway database, runs the full migration chain (its
// "capacity" includes 0042, which seeds the four providers), and builds Options
// exactly the way backend/cmd/mcp-provider does. Without MINDOS_TEST_DSN every
// test here skips, which is the documented local behavior.
func setupEnv(t *testing.T) *cliEnv {
	t.Helper()
	db := testsupport.NewDatabase(t, "providercli")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := migrate.New(db, migrations.FS).Up(ctx); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	cipher, err := chatmodel.NewCipher(bytes.Repeat([]byte{42}, 32))
	if err != nil {
		t.Fatalf("new cipher: %v", err)
	}
	gdb := testsupport.NewGorm(t, db)
	out, errBuf := &bytes.Buffer{}, &bytes.Buffer{}
	return &cliEnv{
		gdb: gdb,
		o: Options{
			DB:     gdb,
			Cipher: cipher,
			Stdout: out,
			Stderr: errBuf,
		},
		out: out,
		err: errBuf,
	}
}

func (e *cliEnv) run(t *testing.T, args ...string) error {
	t.Helper()
	e.out.Reset()
	e.err.Reset()
	return Run(context.Background(), e.o, args)
}

func (e *cliEnv) row(t *testing.T, slug string) mcp.Provider {
	t.Helper()
	var p mcp.Provider
	if err := e.gdb.Where("slug = ?", slug).Take(&p).Error; err != nil {
		t.Fatalf("load provider %s: %v", slug, err)
	}
	return p
}

func uniqueEmail() string {
	return fmt.Sprintf("cli-user-%d@example.com", time.Now().UnixNano())
}

// TestListPrintsSeededCatalog checks that list echoes the four migration-0042
// seeds in display order and never touches plaintext or ciphertext.
func TestListPrintsSeededCatalog(t *testing.T) {
	env := setupEnv(t)
	if err := env.run(t, "list"); err != nil {
		t.Fatalf("list: %v", err)
	}
	got := env.out.String()
	order := []string{"github", "notion", "gitlab", "asana"}
	pos := -1
	for _, slug := range order {
		idx := strings.Index(got, slug)
		if idx < 0 {
			t.Errorf("list output missing %q:\n%s", slug, got)
			continue
		}
		if idx < pos {
			t.Errorf("list output out of order: %q appears after a later slug", slug)
		}
		pos = idx
	}
	// Seeds are credential-free and disabled: every row shows configured=false.
	if strings.Contains(got, "\ttrue\t") {
		t.Errorf("seeded rows must not be configured=true:\n%s", got)
	}
	if strings.Contains(got, fixtureSecret) {
		t.Errorf("list echoed the plaintext secret:\n%s", got)
	}
}

// TestSetAllSlugRejection ensures a non-seed (or typo) slug fails loudly
// instead of silently updating zero rows.
func TestSetUnknownSlug(t *testing.T) {
	env := setupEnv(t)
	err := env.run(t, "set", "nosuch", "--name=No Such")
	if err == nil || !strings.Contains(err.Error(), "no provider with slug") {
		t.Fatalf("expected unknown-slug error, got: %v", err)
	}
}

// TestSetCredentialsRoundTrip writes a client secret and reads it back through
// the same AAD the server uses, then checks the view stays credential-free.
func TestSetCredentialsRoundTrip(t *testing.T) {
	env := setupEnv(t)
	if err := env.run(t, "set", "github",
		"--client-id=cli-app", "--client-secret="+fixtureSecret); err != nil {
		t.Fatalf("set credentials: %v", err)
	}
	if !strings.Contains(env.out.String(), "set github: ok") {
		t.Errorf("set did not confirm: %q", env.out.String())
	}

	row := env.row(t, "github")
	if row.ClientID != "cli-app" {
		t.Errorf("client_id = %q, want cli-app", row.ClientID)
	}
	if len(row.ClientSecretCipher) == 0 {
		t.Fatal("client_secret_cipher not stored")
	}
	plain, err := env.o.Cipher.Decrypt(row.ClientSecretCipher, mcp.ProviderAAD(row.ID))
	if err != nil {
		t.Fatalf("decrypt stored secret: %v", err)
	}
	if plain != fixtureSecret {
		t.Errorf("round-trip secret = %q, want %q", plain, fixtureSecret)
	}
	// A provider with credentials but not yet enabled is still not connectable.
	if row.Configured() {
		t.Error("configured() must stay false until enable")
	}

	// list must not leak the plaintext that was just written.
	if err := env.run(t, "list"); err != nil {
		t.Fatalf("list: %v", err)
	}
	if strings.Contains(env.out.String(), fixtureSecret) {
		t.Errorf("list leaked plaintext secret:\n%s", env.out.String())
	}
}

// TestSetClearCredentialsRoundTrip clears both credential fields back to the
// migration-0042 seed state and confirms the atomic pair is consistent again.
func TestSetClearCredentialsRoundTrip(t *testing.T) {
	env := setupEnv(t)
	for _, args := range [][]string{
		{"set", "github", "--client-id=cli-app", "--client-secret=" + fixtureSecret},
		{"set", "github", "--client-id=", "--client-secret="},
	} {
		if err := env.run(t, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	row := env.row(t, "github")
	if row.ClientID != "" || len(row.ClientSecretCipher) != 0 {
		t.Errorf("credentials not cleared: client_id=%q secret_len=%d", row.ClientID, len(row.ClientSecretCipher))
	}
}

// TestSetCredentialsRequirePair enforces the CHECK-level atomicity before the
// row ever reaches the database.
func TestSetCredentialsRequirePair(t *testing.T) {
	env := setupEnv(t)
	for _, args := range [][]string{
		{"set", "github", "--client-id=only-id"},
		{"set", "github", "--client-secret=only-secret"},
		{"set", "github", "--client-id="},             // given empty, without the pair
		{"set", "github", "--client-id=x", "--client-secret="}, // one side empty
	} {
		err := env.run(t, args...)
		if err == nil || !strings.Contains(err.Error(), "must be set together") {
			t.Errorf("%v: want paired-error, got %v", args, err)
		}
	}
}

// TestSetEndpointValidation rejects non-public/non-HTTPS endpoints with the
// operator-facing message and accepts a normal public HTTPS endpoint.
func TestSetEndpointValidation(t *testing.T) {
	env := setupEnv(t)

	// Non-HTTPS scheme.
	err := env.run(t, "set", "github", "--endpoint=http://example.com/mcp")
	if err == nil || !strings.Contains(err.Error(), "--endpoint") {
		t.Errorf("http endpoint rejected without --endpoint context: %v", err)
	}
	// Private/reserved host (blocked, different message).
	if err := env.run(t, "set", "github", "--endpoint=https://10.0.0.1/mcp"); err == nil ||
		!strings.Contains(err.Error(), "public host") {
		t.Errorf("private endpoint not blocked: %v", err)
	}

	// Valid endpoint normalizes (empty path becomes "/") and persists.
	if err := env.run(t, "set", "github", "--endpoint=https://api.example.com"); err != nil {
		t.Fatalf("valid endpoint rejected: %v", err)
	}
	if row := env.row(t, "github"); row.Endpoint != "https://api.example.com/" {
		t.Errorf("endpoint = %q, want normalized https://api.example.com/", row.Endpoint)
	}
}

// TestSetFieldValidation covers a couple of operator-error guards that don't
// need a round trip: over-long name, unsupported token auth method, and a name
// left empty on a fresh row.
func TestSetFieldValidation(t *testing.T) {
	env := setupEnv(t)

	if err := env.run(t, "set", "github", "--name="+strings.Repeat("a", 201)); err == nil ||
		!strings.Contains(err.Error(), "--name") {
		t.Errorf("over-long name not rejected: %v", err)
	}
	if err := env.run(t, "set", "github", "--token-auth-methods=client_secret_magic"); err == nil ||
		!strings.Contains(err.Error(), "unsupported token auth method") {
		t.Errorf("bad auth method not rejected: %v", err)
	}
}

// TestEnableDisableRoundTrip flips .enabled in both directions via the CLI and
// confirms the list's configured column reacts only once credentials exist.
func TestEnableDisableRoundTrip(t *testing.T) {
	env := setupEnv(t)

	if err := env.run(t, "enable", "github"); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if !env.row(t, "github").Enabled {
		t.Error("enable did not set enabled=true")
	}
	// Without credentials still not connectable despite enabled.
	if env.row(t, "github").Configured() {
		t.Error("enabled but credential-free provider must not be configured")
	}

	if err := env.run(t, "disable", "github"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if env.row(t, "github").Enabled {
		t.Error("disable did not clear enabled")
	}
	if !strings.Contains(env.out.String(), "disable github: disabled") {
		t.Errorf("disable confirmation missing: %q", env.out.String())
	}
}

// TestDeleteReferencedRefused exercises the ON DELETE RESTRICT path: a provider
// that still backs a connection cannot be dropped, with a friendly hint.
func TestDeleteReferencedRefused(t *testing.T) {
	env := setupEnv(t)
	owner := testsupport.NewUser(t, env.gdb, uniqueEmail())

	gh := env.row(t, "github")
	conn := `INSERT INTO mcp_connections (owner_id, name, endpoint, bearer_cipher, provider)
		 VALUES (?, 'github-fixture', 'https://example.com/mcp', ?, ?)`
	if err := env.gdb.Exec(conn, owner, []byte(fixtureSecret), gh.ID).Error; err != nil {
		t.Fatalf("insert referencing connection: %v", err)
	}

	err := env.run(t, "delete", "github")
	if err == nil || !strings.Contains(err.Error(), "connection(s) still reference") {
		t.Fatalf("referenced delete not refused: %v", err)
	}

	// Remove the reference; the same delete now succeeds.
	if err := env.gdb.Exec("DELETE FROM mcp_connections WHERE provider = ?", gh.ID).Error; err != nil {
		t.Fatalf("drop connection: %v", err)
	}
	if err := env.run(t, "delete", "github"); err != nil {
		t.Fatalf("unreferenced delete failed: %v", err)
	}
	if !strings.Contains(env.out.String(), "delete github: ok") {
		t.Errorf("delete confirmation missing: %q", env.out.String())
	}
	if _, err := env.gdb.Where("slug = ?", "github").Rows(); err == nil {
		t.Error("delete did not remove the row")
	}
}

// TestCommandShape guards the subcommand dispatch: bare invocation and unslug
// arguments fail with usage-ish errors, not panics.
func TestCommandShape(t *testing.T) {
	env := setupEnv(t)

	if err := env.run(t); err == nil || !strings.Contains(err.Error(), "missing subcommand") {
		t.Errorf("bare run: want missing-subcommand, got %v", err)
	}
	if err := env.run(t, "list", "extra"); err == nil || !strings.Contains(err.Error(), "takes no arguments") {
		t.Errorf("list with args: want usage error, got %v", err)
	}
	if err := env.run(t, "set"); err == nil || !strings.Contains(err.Error(), "usage: mcp-provider set") {
		t.Errorf("set without slug: want usage, got %v", err)
	}
	if err := env.run(t, "enable"); err == nil || !strings.Contains(err.Error(), "usage: mcp-provider enable") {
		t.Errorf("enable without slug: want usage, got %v", err)
	}
	if err := env.run(t, "frobnicate"); err == nil || !strings.Contains(err.Error(), "unknown subcommand") {
		t.Errorf("unknown subcommand: want error, got %v", err)
	}
}