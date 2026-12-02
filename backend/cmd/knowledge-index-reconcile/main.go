// knowledge-index-reconcile reports or repairs the durable knowledge projection.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/luo303/mindos/backend/internal/config"
	"github.com/luo303/mindos/backend/internal/knowledge"
	"github.com/luo303/mindos/backend/internal/platform"
	"go.uber.org/zap"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("knowledge-index-reconcile", flag.ContinueOnError)
	document := flags.Int64("document-id", 0, "report or requeue this document; omit for all")
	retry := flags.Bool("retry-failed", false, "requeue failed projections")
	rebuild := flags.Bool("rebuild", false, "requeue all projections in scope, including tombstones")
	drain := flags.Bool("drain", false, "apply all currently due work across all documents, for a stopped-server backfill")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *document < 0 || (*retry && *rebuild) || (*drain && *document != 0) {
		return errors.New("invalid projection options; --drain requires all documents")
	}
	settings, err := config.Load()
	if err != nil {
		return err
	}
	logger := zap.NewNop()
	db, err := platform.NewPostgres(ctx, settings.DB, logger)
	if err != nil {
		return err
	}
	defer platform.ClosePostgres(db)
	if !settings.Elastic.Enabled() && (*retry || *rebuild || *drain) {
		return errors.New("index repair requires SEARCH_BACKEND=es")
	}
	repo := knowledge.NewRepository(db)
	if *retry || *rebuild {
		writeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		count, err := repo.RequeueProjections(writeCtx, *document, *rebuild)
		cancel()
		if err != nil {
			return fmt.Errorf("requeue knowledge projections: %w", err)
		}
		fmt.Printf("requeued=%d\n", count)
	}
	if *drain {
		client, err := platform.NewElasticsearch(ctx, settings.Elastic)
		if err != nil {
			return err
		}
		ensureCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err = knowledge.EnsureSearchIndexes(ensureCtx, client, settings.Elastic.IndexPrefix)
		cancel()
		if err != nil {
			return err
		}
		indexer := knowledge.NewSearchIndexer(db, client, settings.Elastic.IndexPrefix, logger)
		for ctx.Err() == nil {
			count, err := indexer.ReconcileDue(ctx, 50)
			if err != nil {
				return err
			}
			if count == 0 {
				break
			}
		}
	}
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	statuses, err := repo.ReadProjectionStatus(readCtx, *document)
	if err != nil {
		return err
	}
	var outstanding int64
	for _, status := range statuses {
		fmt.Printf("%s=%d\n", status.Status, status.Total)
		if status.Status != "synced" {
			outstanding += status.Total
		}
	}
	if *drain && outstanding > 0 {
		return fmt.Errorf("knowledge index still has %d outstanding projections", outstanding)
	}
	return ctx.Err()
}
