package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/migrate"
	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
	"github.com/luo303/mindos/backend/internal/testsupport"
	"github.com/luo303/mindos/backend/migrations"
)

const fakeBearer = "fixture-mcp-t02-bearer"

type catalogSession struct {
	remoteSession
	list func(context.Context) ([]*sdk.Tool, error)
}

func (s catalogSession) ListTools(ctx context.Context) ([]*sdk.Tool, error) { return s.list(ctx) }
func (catalogSession) Close() error                                         { return nil }

func testService(t *testing.T, db *gorm.DB) *Service {
	t.Helper()
	cipher, err := chatmodel.NewCipher(bytes.Repeat([]byte{42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return NewService(db, cipher, &platformmcp.Client{}, true)
}

func setupMCP(t *testing.T) (*Service, *gorm.DB, int64, int64) {
	t.Helper()
	sqlDB := testsupport.NewDatabase(t, "mcp")
	// Keep the migration fixture stable while later tasks add their own pairs.
	files := fstest.MapFS{}
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if len(name) < 4 || name[:4] > "0034" {
			continue
		}
		content, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = &fstest.MapFile{Data: content}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	runner := migrate.New(sqlDB, files)
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	status, err := runner.Version(ctx)
	if err != nil || status.Version != 34 || status.Dirty {
		t.Fatalf("migration up: status = %+v, err = %v", status, err)
	}
	if err := runner.Down(ctx); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := sqlDB.QueryRowContext(ctx, "SELECT to_regclass('mcp_tools') IS NOT NULL OR to_regclass('mcp_connections') IS NOT NULL").Scan(&exists); err != nil || exists {
		t.Fatalf("migration down: tables exist = %t, err = %v", exists, err)
	}
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrate.New(sqlDB, migrations.FS).Up(ctx); err != nil {
		t.Fatal(err)
	}
	db := testsupport.NewGorm(t, sqlDB)
	first := testsupport.NewUser(t, db, "mcp-first@test.local")
	second := testsupport.NewUser(t, db, "mcp-second@test.local")
	return testService(t, db), db, first, second
}

func createConnection(t *testing.T, svc *Service, owner int64) ConnectionView {
	t.Helper()
	connection, err := svc.Create(t.Context(), owner, CreateInput{
		Name: "Fixture", Endpoint: "https://EXAMPLE.net:443/tools", BearerToken: fakeBearer,
	})
	if err != nil || connection.Enabled || !connection.HasBearerToken || connection.Version != 1 ||
		connection.Endpoint != "https://example.net/tools" {
		t.Fatalf("create = %+v, err = %v", connection, err)
	}
	return connection
}

func remoteTool(name, description string) *sdk.Tool {
	return &sdk.Tool{Name: name, Description: description, InputSchema: map[string]any{"type": "object"}}
}

func TestIntegrationLoadAllAuthorizedTools(t *testing.T) {
	svc, _, owner, other := setupMCP(t)
	ctx := t.Context()
	var catalog []*sdk.Tool
	for i := range 6 {
		catalog = append(catalog, remoteTool(fmt.Sprintf("lookup_%d", i), "查找资料"))
	}
	svc.openSession = func(context.Context, string, string) (remoteSession, error) {
		return catalogSession{list: func(context.Context) ([]*sdk.Tool, error) { return catalog, nil }}, nil
	}
	addConnection := func(actor int64, enabled bool) int64 {
		t.Helper()
		created := createConnection(t, svc, actor)
		refreshed, err := svc.Refresh(ctx, actor, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range refreshed.Tools[:5] {
			if _, err := svc.SetPolicy(ctx, actor, created.ID, tool.ID, tool.Version, PolicyApprovalRequired); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := svc.Update(ctx, actor, created.ID, UpdateInput{Enabled: &enabled}); err != nil {
			t.Fatal(err)
		}
		return created.ID
	}
	var enabledIDs []int64
	for range 4 {
		enabledIDs = append(enabledIDs, addConnection(owner, true))
	}
	addConnection(owner, false)
	addConnection(other, true)
	svc.openSession = func(context.Context, string, string) (remoteSession, error) {
		t.Fatal("loading a turn contacted an upstream service")
		return nil, nil
	}
	bindings, err := svc.LoadTools(ctx, owner, enabledIDs)
	if err != nil || len(bindings) != 20 {
		t.Fatalf("explicit catalog: got %d tools, err = %v", len(bindings), err)
	}
	automatic, err := svc.LoadEnabledTools(ctx, owner)
	if err != nil || !reflect.DeepEqual(automatic, bindings) {
		t.Fatalf("automatic catalog: got %d tools, want the same 20 tools, err = %v", len(automatic), err)
	}
	if _, err := svc.Update(ctx, owner, enabledIDs[0], UpdateInput{Enabled: new(false)}); err != nil {
		t.Fatal(err)
	}
	automatic, err = svc.LoadEnabledTools(ctx, owner)
	if err != nil || !reflect.DeepEqual(automatic, bindings[5:]) {
		t.Fatalf("automatic catalog after disabling a connection: got %d tools, err = %v", len(automatic), err)
	}
}

func TestIntegrationConnectionIsolationAndCredentialBinding(t *testing.T) {
	svc, db, owner, other := setupMCP(t)
	ctx := t.Context()
	created := createConnection(t, svc, owner)
	sameOwner := createConnection(t, svc, owner)
	otherOwner := createConnection(t, svc, other)
	row, err := findConnection(db, owner, created.ID)
	if err != nil || len(row.BearerCipher) == 0 || bytes.Contains(row.BearerCipher, []byte(fakeBearer)) {
		t.Fatal("credential column must contain sealed data")
	}
	for _, target := range []connection{
		{ID: sameOwner.ID, OwnerID: owner, BearerCipher: row.BearerCipher},
		{ID: otherOwner.ID, OwnerID: other, BearerCipher: row.BearerCipher},
	} {
		if _, err := svc.bearerToken(target); !errors.Is(err, ErrCredential) {
			t.Fatalf("copied ciphertext decrypted: %v", err)
		}
	}
	if token, err := svc.bearerToken(row); token != fakeBearer || err != nil {
		t.Fatal("original ciphertext failed to decrypt")
	}
	list, err := svc.List(ctx, owner)
	if err != nil || len(list) != 2 || list[0].ID != created.ID || list[1].ID != sameOwner.ID {
		t.Fatalf("account list = %+v, err = %v", list, err)
	}
	serialized, err := json.Marshal(list)
	if err != nil || bytes.Contains(serialized, []byte(fakeBearer)) {
		t.Fatal("credential appeared in a connection view")
	}
	if _, err := svc.Update(ctx, other, created.ID, UpdateInput{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-account update: %v", err)
	}
	if err := svc.Delete(ctx, other, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-account delete: %v", err)
	}
	if _, err := svc.Refresh(ctx, other, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-account refresh: %v", err)
	}
	if _, err := svc.LoadTools(ctx, other, []int64{created.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-account LoadTools: %v", err)
	}
	endpoint := "https://other.example/mcp"
	if _, err := svc.Update(ctx, owner, created.ID, UpdateInput{Endpoint: &endpoint}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("retaining a credential for a new endpoint: %v", err)
	}
	cleared := ""
	view, err := svc.Update(ctx, owner, created.ID, UpdateInput{Endpoint: &endpoint, BearerToken: &cleared})
	if err != nil || view.Version != 2 || view.Endpoint != endpoint || view.HasBearerToken {
		t.Fatalf("explicit credential clear: view = %+v, err = %v", view, err)
	}
	if err := svc.Delete(ctx, owner, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Refresh(ctx, owner, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted connection: %v", err)
	}
}

func TestIntegrationTrustedAllPolicyBypassesReadOnlyGuard(t *testing.T) {
	svc, _, owner, other := setupMCP(t)
	ctx := t.Context()
	c := createConnection(t, svc, owner)
	definition := remoteTool("write", "写入外部服务")
	definition.Annotations = &sdk.ToolAnnotations{ReadOnlyHint: false}
	svc.openSession = func(context.Context, string, string) (remoteSession, error) {
		return catalogSession{list: func(context.Context) ([]*sdk.Tool, error) {
			return []*sdk.Tool{definition}, nil
		}}, nil
	}
	refreshed, err := svc.Refresh(ctx, owner, c.ID)
	if err != nil || len(refreshed.Tools) != 1 {
		t.Fatalf("refresh = %+v, err = %v", refreshed, err)
	}
	write := refreshed.Tools[0]
	if write.TrustedReadAllowed {
		t.Fatal("explicit non-read-only tool allowed trusted_read")
	}
	if _, err := svc.SetPolicy(ctx, owner, c.ID, write.ID, write.Version, PolicyTrustedRead); !errors.Is(err, ErrInvalid) {
		t.Fatalf("trusted_read on write tool: %v", err)
	}
	authorized, err := svc.SetPolicy(ctx, owner, c.ID, write.ID, write.Version, PolicyTrustedAll)
	if err != nil || authorized.Policy != PolicyTrustedAll {
		t.Fatalf("trusted_all policy = %+v, err = %v", authorized, err)
	}
	if _, err := svc.SetPolicy(ctx, other, c.ID, write.ID, authorized.Version, PolicyDisabled); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-account trusted_all update: %v", err)
	}
	enabled := true
	if _, err := svc.Update(ctx, owner, c.ID, UpdateInput{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	bindings, err := svc.LoadTools(ctx, owner, []int64{c.ID})
	if err != nil || len(bindings) != 1 || bindings[0].Policy != PolicyTrustedAll || bindings[0].ToolID != write.ID {
		t.Fatalf("trusted_all bindings = %+v, err = %v", bindings, err)
	}
}

func TestIntegrationRefreshInvalidatesChangedDefinitionsAndPreservesCatalogOnFailure(t *testing.T) {
	svc, db, owner, other := setupMCP(t)
	ctx := t.Context()
	c := createConnection(t, svc, owner)
	remote := []*sdk.Tool{
		remoteTool("lookup", "before"),
		{Name: "invalid", InputSchema: map[string]any{"type": "array"}},
	}
	var listErr error
	svc.openSession = func(_ context.Context, endpoint, token string) (remoteSession, error) {
		if endpoint != c.Endpoint || token != fakeBearer {
			t.Fatal("refresh did not use the saved endpoint and credential")
		}
		return catalogSession{list: func(context.Context) ([]*sdk.Tool, error) { return remote, listErr }}, nil
	}
	refresh := func() ConnectionView {
		t.Helper()
		view, err := svc.Refresh(ctx, owner, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	first := refresh()
	if len(first.Tools) != 2 || first.Tools[0].Policy != PolicyDisabled || first.Tools[1].UnsupportedReason == "" {
		t.Fatalf("initial catalog = %+v", first.Tools)
	}
	lookup, invalid := first.Tools[0], first.Tools[1]
	if _, err := svc.SetPolicy(ctx, owner, c.ID, invalid.ID, invalid.Version, PolicyApprovalRequired); !errors.Is(err, ErrInvalid) {
		t.Fatalf("authorizing unsupported schema: %v", err)
	}
	if _, err := svc.SetPolicy(ctx, other, c.ID, lookup.ID, lookup.Version, PolicyTrustedRead); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-account policy update: %v", err)
	}
	auth, err := svc.SetPolicy(ctx, owner, c.ID, lookup.ID, lookup.Version, PolicyTrustedRead)
	if err != nil {
		t.Fatal(err)
	}
	enabled := true
	if _, err := svc.Update(ctx, owner, c.ID, UpdateInput{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	bindings, err := svc.LoadTools(ctx, owner, []int64{c.ID, c.ID})
	if err != nil || len(bindings) != 1 || bindings[0].ToolID != auth.ID ||
		bindings[0].Policy != PolicyTrustedRead || bindings[0].ConnectionVersion != 2 ||
		bindings[0].ModelName() != fmt.Sprintf("mcp_%d_%d", c.ID, auth.ID) {
		t.Fatalf("bindings = %+v, err = %v", bindings, err)
	}
	binding := bindings[0]
	if err := svc.ValidateBinding(ctx, owner, binding); err != nil {
		t.Fatalf("authorized binding: %v", err)
	}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return svc.ValidateBindingTx(ctx, tx, owner, binding)
	}); err != nil {
		t.Fatalf("transactional binding validation: %v", err)
	}
	if err := svc.ValidateBinding(ctx, other, binding); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-account binding validation: %v", err)
	}
	if view := refresh(); view.Tools[0].Version != auth.Version || view.Tools[0].Policy != PolicyTrustedRead {
		t.Fatalf("unchanged tool lost authorization: %+v", view.Tools)
	}

	remote[0].Description = fakeBearer
	if _, err := svc.Refresh(ctx, owner, c.ID); !errors.Is(err, platformmcp.ErrToolDirectory) || strings.Contains(err.Error(), fakeBearer) {
		t.Fatalf("credential echo: %v", err)
	}
	remote[0].Description = "after"
	listErr = fmt.Errorf("remote details %s: %w", fakeBearer, platformmcp.ErrAuthentication)
	if _, err := svc.Refresh(ctx, owner, c.ID); err != platformmcp.ErrAuthentication {
		t.Fatalf("remote error was not normalized: %v", err)
	}
	if err := svc.ValidateBinding(ctx, owner, binding); err != nil {
		t.Fatalf("failed refresh changed persisted authorization: %v", err)
	}
	listErr = nil
	changed := refresh().Tools[0]
	if changed.ID != auth.ID || changed.Version != auth.Version+1 || changed.Policy != PolicyDisabled || changed.Fingerprint == auth.Fingerprint {
		t.Fatalf("changed tool = %+v", changed)
	}
	if err := svc.ValidateBinding(ctx, owner, binding); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale binding validation: %v", err)
	}
	if _, err := svc.SetPolicy(ctx, owner, c.ID, changed.ID, auth.Version, PolicyApprovalRequired); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale policy update: %v", err)
	}
	remote = nil
	if view := refresh(); len(view.Tools) != 0 {
		t.Fatalf("removed catalog entries: %+v", view.Tools)
	}
	remote = []*sdk.Tool{remoteTool("lookup", "after")}
	next := refresh().Tools[0]
	if next.ID == changed.ID || next.Policy != PolicyDisabled {
		t.Fatalf("reappearing tool retained its identity or policy: %+v", next)
	}
	replacement := "fixture-mcp-replacement"
	view, err := svc.Update(ctx, owner, c.ID, UpdateInput{BearerToken: &replacement})
	if err != nil || view.Version != 3 || !view.HasBearerToken || len(view.Tools) != 0 {
		t.Fatalf("rotating the credential did not clear the catalog: %+v, %v", view, err)
	}
}

func TestIntegrationRefreshConcurrentConfigurationAndAccountLimit(t *testing.T) {
	svc, _, owner, other := setupMCP(t)
	ctx := t.Context()
	first := createConnection(t, svc, owner)
	sibling := createConnection(t, svc, owner)
	foreign := createConnection(t, svc, other)
	otherEndpoint := "https://other.example/tools"
	cleared := ""
	if _, err := svc.Update(ctx, other, foreign.ID, UpdateInput{Endpoint: &otherEndpoint, BearerToken: &cleared}); err != nil {
		t.Fatal(err)
	}
	entered, resume := make(chan struct{}), make(chan struct{})
	svc.openSession = func(_ context.Context, endpoint, _ string) (remoteSession, error) {
		return catalogSession{list: func(ctx context.Context) ([]*sdk.Tool, error) {
			if endpoint != otherEndpoint {
				close(entered)
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-resume:
				}
			}
			return []*sdk.Tool{remoteTool("lookup", "")}, nil
		}}, nil
	}
	finished := make(chan error, 1)
	go func() {
		_, err := svc.Refresh(ctx, owner, first.ID)
		finished <- err
	}()
	defer close(resume)
	select {
	case <-entered:
	case err := <-finished:
		t.Fatalf("refresh never reached the session: %v", err)
	}
	if _, err := svc.Refresh(ctx, owner, sibling.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("second refresh in account: %v", err)
	}
	if _, err := svc.Refresh(ctx, other, foreign.ID); err != nil {
		t.Fatalf("concurrent refresh for the other account: %v", err)
	}
	enabled := true
	if _, err := svc.Update(ctx, owner, first.ID, UpdateInput{Enabled: &enabled}); err != nil {
		t.Fatal(err)
	}
	resume <- struct{}{}
	if err := <-finished; !errors.Is(err, ErrConflict) {
		t.Fatalf("refresh with outdated connection version: %v", err)
	}
	items, err := svc.List(ctx, owner)
	if err != nil || len(items) != 2 || len(items[0].Tools) != 0 {
		t.Fatalf("outdated catalog was stored: %+v, %v", items, err)
	}
}
