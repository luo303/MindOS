package mcp

import (
	"encoding/json"
	"os"
	"testing"
)

func TestPublicMCPManualSmoke(t *testing.T) {
	endpoint := os.Getenv("MINDOS_MCP_SMOKE_ENDPOINT")
	if endpoint == "" {
		t.Skip("set MINDOS_MCP_SMOKE_ENDPOINT to opt into live MCP verification")
	}
	credential := os.Getenv("DASHSCOPE_API_KEY")
	if credential == "" {
		t.Skip("provide a local DASHSCOPE_API_KEY; do not paste a credential into test arguments")
	}
	session, err := (&Client{}).Connect(t.Context(), endpoint, credential)
	if err != nil {
		t.Fatalf("MCP handshake: %v", err)
	}
	defer func() { _ = session.Close() }()
	directory, err := session.ListTools(t.Context())
	if err != nil || len(directory) == 0 {
		t.Fatalf("MCP discovery: tools=%d, error=%v", len(directory), err)
	}
	t.Logf("MCP returned %d tool definitions", len(directory))
	name := os.Getenv("MINDOS_MCP_SMOKE_READ_TOOL")
	if name == "" {
		return
	}
	arguments := json.RawMessage(os.Getenv("MINDOS_MCP_SMOKE_READ_ARGS"))
	if !json.Valid(arguments) {
		t.Fatal("set MINDOS_MCP_SMOKE_READ_ARGS to valid JSON before opting into a tool call")
	}
	for _, tool := range directory {
		if tool.Name == name {
			result, err := session.CallTool(t.Context(), name, arguments)
			if err != nil {
				t.Fatalf("MCP read: %v", err)
			}
			if result.IsError {
				t.Fatal("MCP tool returned an error")
			}
			t.Log("one operator-selected read call returned successfully")
			return
		}
	}
	t.Fatal("operator-selected read tool is not in the published directory")
}
