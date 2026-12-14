// mcp-provider manages the built-in MCP provider catalog (mcp_providers)
// directly in the database, without a server process.
//
// It reads the same .env as the server, connects to the same PostgreSQL, and
// loads the same master key, so a client secret written here is exactly the
// ciphertext the server can decrypt at runtime. The command never prints a
// stored secret back to the terminal: list reports state, set only encrypts.
//
//	# 列出服务商及配置状态（不回显密文）
//	go run ./cmd/mcp-provider list
//
//	# 补齐 GitHub 的 OAuth 凭据并开启
//	go run ./cmd/mcp-provider set github --client-id=xxx --client-secret=xxx
//	go run ./cmd/mcp-provider enable github
//
// The catalog metadata (endpoints, scopes, ...) ships in migration 0042 and is
// updated in place with `set`; direct INSERTs via psql are supported for
// providers not in the seed set. See README for full operator instructions.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"go.uber.org/zap"

	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/config"
	"github.com/luo303/mindos/backend/internal/platform"
	"github.com/luo303/mindos/backend/internal/providercli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// flag.ErrHelp surfaces from subcommand --help and must exit 0, like the
	// other operational commands. Everything else is a real failure.
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	// Same connection setup as the server: platform.NewPostgres opens a GORM
	// connection and pings it with the configured timeout, so "DB is down"
	// fails fast at command start rather than inside the first query.
	db, err := platform.NewPostgres(ctx, cfg.DB, zap.NewNop())
	if err != nil {
		return err
	}
	defer func() { _ = platform.ClosePostgres(db) }()

	// Master key is what makes stored client secrets decryptable by the server
	// at runtime. Loading it here (instead of letting providercli do it) keeps
	// the same source of truth: MINDOS_MASTER_KEY, then dir/master.key.
	key, err := chatmodel.LoadMasterKey(cfg.Crypto.MasterKey, cfg.App.DataDir)
	if err != nil {
		return fmt.Errorf("load master key: %w", err)
	}
	cipher, err := chatmodel.NewCipher(key)
	if err != nil {
		return fmt.Errorf("new cipher: %w", err)
	}

	return providercli.Run(ctx, providercli.Options{
		DB:     db,
		Cipher: cipher,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}, args)
}