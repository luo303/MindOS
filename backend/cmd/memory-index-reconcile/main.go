// memory-index-reconcile checks or repairs the long-term memory search index.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/luo303/mindos/backend/internal/config"
	"github.com/luo303/mindos/backend/internal/memory"
	"github.com/luo303/mindos/backend/internal/platform"
	"go.uber.org/zap"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("memory-index-reconcile", flag.ContinueOnError)
	flags.SetOutput(stderr)
	owner := flags.Int64("owner-id", 0, "check one owner; omit to check all owners")
	apply := flags.Bool("apply", false, "write missing or outdated read-model documents")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *owner < 0 || flags.NArg() != 0 {
		return errors.New("expected a positive --owner-id or no owner filter, and no positional arguments")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if !cfg.Elastic.Enabled() {
		return errors.New("memory-index-reconcile requires SEARCH_BACKEND=es")
	}
	db, err := platform.NewPostgres(ctx, cfg.DB, zap.NewNop())
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	client, err := platform.NewElasticsearch(ctx, cfg.Elastic)
	if err != nil {
		return err
	}
	service := memory.NewService(memory.NewRepository(db)).WithEmbeddings(nil, cfg.Embedding.APIBase, cfg.Embedding.Model)
	report, err := service.ReconcileIndex(ctx, memory.NewIndex(client, cfg.Elastic.IndexPrefix), *owner, *apply)
	_, _ = fmt.Fprintf(stdout, "apply=%t checked=%d missing=%d behind=%d ahead=%d repaired=%d failed=%d\n",
		*apply, report.Checked, report.Missing, report.Behind, report.Ahead, report.Repaired, report.Failed)
	return err
}
