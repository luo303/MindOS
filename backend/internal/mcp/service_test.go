package mcp

import (
	"context"
	"errors"
	"testing"
)

func TestDeploymentDisabledBeforeStorageOrNetwork(t *testing.T) {
	svc := &Service{}
	ctx := t.Context()
	if _, err := svc.Refresh(ctx, 1, 1); !errors.Is(err, ErrDisabled) {
		t.Fatalf("Refresh error = %v", err)
	}
	if _, err := svc.List(ctx, 1); !errors.Is(err, ErrDisabled) {
		t.Fatalf("List error = %v", err)
	}
	if _, err := svc.LoadTools(ctx, 1, []int64{1}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("LoadTools error = %v", err)
	}
	if err := svc.ValidateBinding(ctx, 1, ToolBinding{}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("ValidateBinding error = %v", err)
	}
	if tools, err := svc.LoadTools(ctx, 1, nil); len(tools) != 0 || err != nil {
		t.Fatalf("empty selection: tools = %v, err = %v", tools, err)
	}
}

func TestPerAccountCallLimit(t *testing.T) {
	svc := &Service{enabled: true}
	ctx := t.Context()
	acquire := func(ownerID int64) func() {
		t.Helper()
		release, err := svc.AcquireCall(ctx, ownerID)
		if err != nil {
			t.Fatalf("account %d: AcquireCall error = %v", ownerID, err)
		}
		t.Cleanup(release)
		return release
	}
	one := acquire(1)
	acquire(1)
	if _, err := svc.AcquireCall(ctx, 1); !errors.Is(err, ErrBusy) {
		t.Fatalf("third call error = %v", err)
	}
	acquire(2)
	one()
	one()
	acquire(1)
	if _, err := svc.AcquireCall(ctx, 1); !errors.Is(err, ErrBusy) {
		t.Fatalf("double release freed a slot: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := svc.AcquireCall(canceled, 3); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled call error = %v", err)
	}
}
