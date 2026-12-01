package main

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"strings"
	"testing"
)

func TestReconcileCommandHelpAdvertisesExplicitWrites(t *testing.T) {
	var help bytes.Buffer
	if err := run(t.Context(), []string{"--help"}, io.Discard, &help); !errors.Is(err, flag.ErrHelp) || !strings.Contains(help.String(), "-apply") || !strings.Contains(help.String(), "-owner-id") {
		t.Fatalf("missing safe invocation help: %s (%v)", help.String(), err)
	}
}

func TestReconcileCommandRejectsNegativeOwnerBeforeConnecting(t *testing.T) {
	err := run(t.Context(), []string{"--owner-id=-1", "--apply"}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "positive --owner-id") {
		t.Fatalf("negative owner was not rejected: %v", err)
	}
}
