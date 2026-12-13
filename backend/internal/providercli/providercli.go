// Package providercli implements the mcp-provider operational command.
//
// It reads and writes the mcp_providers catalog directly (no server process),
// sealing/unsealing client secrets with the same master cipher and AAD the
// server uses (mcp.ProviderAAD). Plaintext secrets never appear in output:
// list only reports state, set only encrypts, and nothing ever decrypts a
// stored secret back to the terminal.
package providercli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/chatmodel"
)

// Options carries the command's dependencies. main wires the real DB, cipher
// and writers; tests inject fakes and buffers.
type Options struct {
	DB     *gorm.DB
	Cipher *chatmodel.Cipher
	Stdout io.Writer
	Stderr io.Writer
}

// usage is the top-level help shown before and instead of a subcommand shape.
const usage = `mcp-provider manages the built-in MCP provider catalog in the database.

Subcommands:
  list                          list providers and their configured state
  set <slug> [flags]            update metadata and/or OAuth credentials
  enable <slug>                 set .enabled = true
  disable <slug>                set .enabled = false
  delete <slug> (alias rm)      remove an unreferenced provider

Run a single provider (requires a row; seeds come from migration 0042):
  Existing provider            set updates fields in place, never inserts.
  Directly INSERT via psql      adding a brand-new provider is supported too.

The command reads backend/.env for the same DB and master key the server
uses, so a secret written here is exactly what the server can decrypt.
`

// Run dispatches a subcommand. Returned errors are printed by the caller;
// flag.ErrHelp is passed through so main can exit 0 for -h/--help.
func Run(ctx context.Context, o Options, args []string) error {
	if o.Stdout == nil {
		o.Stdout = io.Discard
	}
	if o.Stderr == nil {
		o.Stderr = io.Discard
	}
	if len(args) == 0 {
		fmt.Fprint(o.Stderr, usage)
		return errors.New("missing subcommand: list | set | enable | disable | delete")
	}
	switch args[0] {
	case "list":
		if len(args) != 1 {
			return errors.New("list takes no arguments")
		}
		return runList(ctx, o)
	case "set":
		return runSet(ctx, o, args[1:])
	case "enable":
		return runSetEnabled(ctx, o, args[1:], true)
	case "disable":
		return runSetEnabled(ctx, o, args[1:], false)
	case "delete", "rm":
		return runDelete(ctx, o, args[1:])
	default:
		fmt.Fprint(o.Stderr, usage)
		return fmt.Errorf("unknown subcommand %q: list | set | enable | disable | delete", args[0])
	}
}

// newFlagSet returns a per-subcommand FlagSet with error handling that lets
// the help error propagate and keeps flag output off the default stderr.
func newFlagSet(name string, o Options) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(o.Stderr)
	return fs
}