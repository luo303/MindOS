package oauth_test

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/migrate"
	"github.com/luo303/mindos/backend/internal/platform/oauth"
	"github.com/luo303/mindos/backend/internal/testsupport"
	"github.com/luo303/mindos/backend/migrations"
)

func TestStateUseRequiresMatchingPurposeAndBrowser(t *testing.T) {
	ctx := t.Context()
	db := testsupport.NewDatabase(t, "oauth")
	if err := migrate.New(db, migrations.FS).Up(ctx); err != nil {
		t.Fatal(err)
	}
	gdb := testsupport.NewGorm(t, db)
	cipher, err := chatmodel.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	store := oauth.NewStore(gdb, cipher)
	type payload struct{ Verifier string }
	state, err := store.Save(ctx, "mcp", "account/session", payload{"test-verifier"})
	if err != nil {
		t.Fatal(err)
	}
	for _, wrong := range [][2]string{{"github_login", "account/session"}, {"mcp", "account/other"}} {
		var got payload
		if err := store.Take(ctx, wrong[0], wrong[1], state, &got); !errors.Is(err, oauth.ErrState) {
			t.Fatalf("unexpected state check: %v", err)
		}
	}
	var won atomic.Int32
	var workers sync.WaitGroup
	for range 2 {
		workers.Go(func() {
			var got payload
			err := store.Take(ctx, "mcp", "account/session", state, &got)
			if err == nil && got.Verifier == "test-verifier" {
				won.Add(1)
			} else if !errors.Is(err, oauth.ErrState) {
				t.Errorf("unexpected state claim: %v", err)
			}
		})
	}
	workers.Wait()
	if won.Load() != 1 {
		t.Fatal("state must be consumed exactly once")
	}
	state, err = store.Save(ctx, "mcp", "account/session", payload{"expired"})
	if err != nil {
		t.Fatal(err)
	}
	if err := gdb.Exec("UPDATE oauth_flows SET expires_at = now() - interval '1 minute'").Error; err != nil {
		t.Fatal(err)
	}
	var got payload
	if err := store.Take(ctx, "mcp", "account/session", state, &got); !errors.Is(err, oauth.ErrState) {
		t.Fatalf("expired state: %v", err)
	}
}
