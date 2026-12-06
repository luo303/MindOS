package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCatalogFingerprint(t *testing.T) {
	remote := &sdk.Tool{
		Name:        "lookup",
		Description: strings.Repeat("查", 1500),
		InputSchema: json.RawMessage(`{"type":"object","properties":{"term":{"type":"string"}}}`),
	}
	first, err := catalogTool(remote, "")
	if err != nil || first.UnsupportedReason != "" || first.Policy != PolicyDisabled {
		t.Fatalf("catalog tool = %+v, err = %v", first, err)
	}
	if len(first.Description) > 1024 {
		t.Fatalf("description has %d bytes", len(first.Description))
	}
	remote.InputSchema = json.RawMessage(`{ "properties": {"term":{"type":"string"}}, "type": "object" }`)
	reordered, err := catalogTool(remote, "")
	if err != nil || reordered.Fingerprint != first.Fingerprint {
		t.Fatalf("equivalent JSON changed the fingerprint: %+v, err = %v", reordered, err)
	}
	remote.Description += "文"
	changed, _ := catalogTool(remote, "")
	if changed.Fingerprint == first.Fingerprint {
		t.Fatal("a change beyond the display description limit kept the fingerprint")
	}
	remote.Annotations = &sdk.ToolAnnotations{ReadOnlyHint: true}
	annotated, _ := catalogTool(remote, "")
	if annotated.Fingerprint == changed.Fingerprint || annotated.BlocksTrustedRead {
		t.Fatal("the read-only hint was lost or incorrectly restricted")
	}
	destructive := true
	remote.Annotations.DestructiveHint = &destructive
	destructiveTool, _ := catalogTool(remote, "")
	if !destructiveTool.BlocksTrustedRead || destructiveTool.Fingerprint == annotated.Fingerprint {
		t.Fatal("the explicit destructive hint was ignored")
	}
}

func TestUnsupportedSchemaRemainsInCatalog(t *testing.T) {
	for _, schema := range []string{
		`{"type":"array"}`,
		`{"type":"object","properties":{"q":{"$ref":"https://example.com/schema"}}}`,
		`{"type":"object","properties":{"q":{"$ref":"#"}}}`,
		`{"type":"object","properties":{"q":{"pattern":"["}}}`,
	} {
		candidate, err := catalogTool(&sdk.Tool{Name: "lookup", InputSchema: json.RawMessage(schema)}, "")
		if err != nil || candidate.Name != "lookup" || candidate.UnsupportedReason == "" {
			t.Errorf("schema %s: candidate = %+v, err = %v", schema, candidate, err)
		}
	}
	candidate, err := catalogTool(&sdk.Tool{
		Name:        "lookup",
		InputSchema: json.RawMessage(`{"type":"object","$defs":{"q":{"type":"string"}},"properties":{"q":{"$ref":"#/$defs/q"}}}`),
	}, "")
	if err != nil || candidate.UnsupportedReason != "" {
		t.Fatalf("local acyclic reference: candidate = %+v, err = %v", candidate, err)
	}
}

func TestCatalogRejectsCredentialEcho(t *testing.T) {
	_, err := catalogTool(&sdk.Tool{Name: "lookup", InputSchema: json.RawMessage(
		`{"type":"object","properties":{"q":{"type":"string","default":"fake-t02-bearer"}}}`,
	)}, "fake-t02-bearer")
	if err == nil || strings.Contains(err.Error(), "fake-t02-bearer") {
		t.Fatalf("credential echo: error = %v", err)
	}
}
