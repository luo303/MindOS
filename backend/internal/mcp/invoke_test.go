package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type invokeSession struct {
	catalogSession
	call func(string, json.RawMessage) (*sdk.CallToolResult, error)
}

func (session invokeSession) CallTool(_ context.Context, name string, args json.RawMessage) (*sdk.CallToolResult, error) {
	return session.call(name, args)
}

func TestIntegrationPreflightAndInvokeOnce(t *testing.T) {
	service, _, owner, other := setupMCP(t)
	conn := createConnection(t, service, owner)
	definition := remoteTool("search", "initial")
	var calls int
	service.openSession = func(context.Context, string, string) (remoteSession, error) {
		return invokeSession{
			catalogSession: catalogSession{list: func(context.Context) ([]*sdk.Tool, error) {
				return []*sdk.Tool{definition}, nil
			}},
			call: func(name string, args json.RawMessage) (*sdk.CallToolResult, error) {
				calls++
				if name != "search" || string(args) != `{"query":"sample"}` {
					t.Fatalf("unexpected request: %q %s", name, args)
				}
				return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "found"}}}, nil
			},
		}, nil
	}
	ctx := t.Context()
	view, err := service.Refresh(ctx, owner, conn.ID)
	if err != nil {
		t.Fatal(err)
	}
	tool := view.Tools[0]
	if _, err := service.SetPolicy(ctx, owner, conn.ID, tool.ID, tool.Version, PolicyTrustedRead); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Update(ctx, owner, conn.ID, UpdateInput{Enabled: new(true)}); err != nil {
		t.Fatal(err)
	}
	bindings, err := service.LoadTools(ctx, owner, []int64{conn.ID})
	if err != nil || len(bindings) != 1 {
		t.Fatalf("bindings=%v err=%v", bindings, err)
	}
	binding := bindings[0]
	arguments := json.RawMessage(`{"query":"sample"}`)
	if _, err := service.Prepare(ctx, other, binding, arguments); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other account: %v", err)
	}
	definition.Description = "changed"
	if _, err := service.Prepare(ctx, owner, binding, arguments); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed remote definition: %v", err)
	}
	if calls != 0 {
		t.Fatal("unapproved call sent")
	}
	definition.Description = "initial"
	prepared, err := service.Prepare(ctx, owner, binding, arguments)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Close()
	if result, ok := prepared.Invoke(ctx); !ok || result != `{"text":["found"]}` {
		t.Fatalf("invoke = %q, %t", result, ok)
	}
	if _, ok := prepared.Invoke(ctx); ok || calls != 1 {
		t.Fatalf("invoke was replayed: %d", calls)
	}
}

func TestValidateArgumentsRejectsDuplicateKeysAndPreservesExactIntegers(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","required":["id"],"properties":{"id":{"type":"integer","minimum":1}}}`)
	for _, input := range []string{`{"id":0}`, `{"id":9007199254740993,"id":0}`, `{"id":9007199254740993,"meta":{"x":1,"x":2}}`, `{"id":1e10000000}`, `{}{}`} {
		if _, err := ValidateArguments(schema, json.RawMessage(input)); err == nil {
			t.Errorf("invalid input accepted: %s", input)
		}
	}
	args, err := ValidateArguments(schema, json.RawMessage(`{ "id": 9007199254740993 }`))
	if err != nil || string(args) != `{"id":9007199254740993}` {
		t.Fatalf("exact integer: %s, %v", args, err)
	}
	oversized := json.RawMessage(`{"id":1,"padding":"` + strings.Repeat("x", maxToolArguments) + `"}`)
	if _, err := ValidateArguments(schema, oversized); err == nil {
		t.Fatal("tool arguments exceeded the independent 16 KiB limit")
	}
}

func TestToolResultNeverExposesCredentialOrBinary(t *testing.T) {
	result := &sdk.CallToolResult{Content: []sdk.Content{
		&sdk.TextContent{Text: "keep text"},
		&sdk.ImageContent{Data: []byte("not text"), MIMEType: "image/png"},
	}}
	if got := toolResultContent(result, "test-credential"); got != `{"text":["keep text"]}` {
		t.Fatalf("tool content = %s", got)
	}
	result.StructuredContent = map[string]any{"echo": "test-credential"}
	if got := toolResultContent(result, "test-credential"); got != "" {
		t.Fatalf("credential echo: %s", got)
	}
}

func TestOversizedSearchResultRetainsLeadingSources(t *testing.T) {
	result := &sdk.CallToolResult{Content: []sdk.Content{
		&sdk.TextContent{Text: "报道：https://example.net/news\n" + strings.Repeat("新闻摘要", maxToolPayload)},
	}}
	got := toolResultContent(result, "test-credential")
	if !strings.Contains(got, "https://example.net/news") || !strings.Contains(got, "截断") || len(got) > maxToolPayload || !utf8.ValidString(got) {
		t.Fatalf("expected a bounded excerpt retaining the source, got %d bytes", len(got))
	}
	result.Content = append(result.Content, &sdk.TextContent{Text: "echo test-credential"})
	if got := toolResultContent(result, "test-credential"); got != "" {
		t.Fatal("credential scan must also cover the discarded tail")
	}
}
