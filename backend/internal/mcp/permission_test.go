package mcp

import (
	"context"
	"errors"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestIntegrationConnectionPermissionPresets(t *testing.T) {
	svc, _, owner, other := setupMCP(t)
	ctx := t.Context()
	c := createConnection(t, svc, owner)
	read := remoteTool("read", "读取")
	read.Annotations = &sdk.ToolAnnotations{ReadOnlyHint: true}
	write := remoteTool("write", "写入")
	write.Annotations = &sdk.ToolAnnotations{ReadOnlyHint: false}
	broken := &sdk.Tool{Name: "broken", InputSchema: map[string]any{"type": "array"}}
	svc.openSession = func(context.Context, string, string) (remoteSession, error) {
		return catalogSession{list: func(context.Context) ([]*sdk.Tool, error) {
			return []*sdk.Tool{read, write, broken}, nil
		}}, nil
	}
	refreshed, err := svc.Refresh(ctx, owner, c.ID)
	if err != nil || len(refreshed.Tools) != 3 || refreshed.Permission != PermissionCustom {
		t.Fatalf("refresh = %+v, err = %v", refreshed, err)
	}
	byName := make(map[string]ToolView, len(refreshed.Tools))
	for _, tool := range refreshed.Tools {
		byName[tool.Name] = tool
	}
	if byName["read"].TrustedReadAllowed == false || byName["write"].TrustedReadAllowed || byName["broken"].UnsupportedReason == "" {
		t.Fatalf("tool capabilities = %+v", refreshed.Tools)
	}

	readOnly, err := svc.SetPermission(ctx, owner, c.ID, PermissionReadOnly)
	if err != nil || readOnly.Permission != PermissionReadOnly {
		t.Fatalf("read_only = %+v, err = %v", readOnly, err)
	}
	byName = permissionTools(readOnly)
	if byName["read"].Policy != PolicyTrustedRead || byName["write"].Policy != PolicyApprovalRequired ||
		byName["broken"].Policy != PolicyDisabled {
		t.Fatalf("read_only policies = %+v", readOnly.Tools)
	}
	readVersion, writeVersion, brokenVersion := byName["read"].Version, byName["write"].Version, byName["broken"].Version
	again, err := svc.SetPermission(ctx, owner, c.ID, PermissionReadOnly)
	if err != nil || again.Permission != PermissionReadOnly {
		t.Fatalf("idempotent read_only = %+v, err = %v", again, err)
	}
	byName = permissionTools(again)
	if byName["read"].Version != readVersion || byName["write"].Version != writeVersion || byName["broken"].Version != brokenVersion {
		t.Fatalf("idempotent read_only changed versions: %+v", again.Tools)
	}

	alwaysAsk, err := svc.SetPermission(ctx, owner, c.ID, PermissionAlwaysAsk)
	if err != nil || alwaysAsk.Permission != PermissionAlwaysAsk {
		t.Fatalf("always_ask = %+v, err = %v", alwaysAsk, err)
	}
	byName = permissionTools(alwaysAsk)
	if byName["read"].Policy != PolicyApprovalRequired || byName["write"].Policy != PolicyApprovalRequired ||
		byName["broken"].Policy != PolicyDisabled || byName["broken"].Version != brokenVersion {
		t.Fatalf("always_ask policies = %+v", alwaysAsk.Tools)
	}

	all, err := svc.SetPermission(ctx, owner, c.ID, PermissionAll)
	if err != nil || all.Permission != PermissionAll {
		t.Fatalf("all = %+v, err = %v", all, err)
	}
	byName = permissionTools(all)
	if byName["read"].Policy != PolicyTrustedAll || byName["write"].Policy != PolicyTrustedAll ||
		byName["broken"].Policy != PolicyDisabled {
		t.Fatalf("all policies = %+v", all.Tools)
	}

	readTool := byName["read"]
	if _, err := svc.SetPolicy(ctx, owner, c.ID, readTool.ID, readTool.Version, PolicyDisabled); err != nil {
		t.Fatal(err)
	}
	listed, err := svc.List(ctx, owner)
	if err != nil || len(listed) != 1 || listed[0].Permission != PermissionCustom {
		t.Fatalf("custom projection = %+v, err = %v", listed, err)
	}
	if _, err := svc.SetPermission(ctx, owner, c.ID, Permission("unknown")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown mode: %v", err)
	}
	if _, err := svc.SetPermission(ctx, other, c.ID, PermissionAll); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-account permission: %v", err)
	}
	empty := createConnection(t, svc, owner)
	if empty.Permission != PermissionUnset {
		t.Fatalf("connection without tools permission = %q, want unset", empty.Permission)
	}
	if _, err := svc.SetPermission(ctx, owner, empty.ID, PermissionAll); !errors.Is(err, ErrInvalid) {
		t.Fatalf("permission without tools: %v", err)
	}
}

func permissionTools(view ConnectionView) map[string]ToolView {
	tools := make(map[string]ToolView, len(view.Tools))
	for _, tool := range view.Tools {
		tools[tool.Name] = tool
	}
	return tools
}
