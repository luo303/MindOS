package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/luo303/mindos/backend/internal/chatmodel"
)

func TestNativeModelClientStreamsOrderedToolsAndUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Temperature   *float32 `json:"temperature"`
			MaxTokens     int      `json:"max_tokens"`
			Stream        bool     `json:"stream"`
			StreamOptions struct {
				IncludeUsage bool `json:"include_usage"`
			} `json:"stream_options"`
			Messages []struct {
				ToolCallID string `json:"tool_call_id"`
			} `json:"messages"`
			Tools []struct {
				Function struct{ Name string }
			} `json:"tools"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if request.URL.Path != "/proxy/v2/chat/completions" || request.Header.Get("Authorization") != "Bearer fixture-key" ||
			payload.Temperature == nil || *payload.Temperature != 0 || !payload.Stream || !payload.StreamOptions.IncludeUsage || payload.MaxTokens != 20 ||
			len(payload.Tools) != 1 || payload.Tools[0].Function.Name != "lookup" || len(payload.Messages) != 3 || payload.Messages[2].ToolCallID != "previous" {
			t.Errorf("unexpected request: %s %+v", request.URL.Path, payload)
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range []string{
			`{"choices":[{"index":0,"delta":{"content":"先查。","reasoning_content":"我需要先查。","tool_calls":[{"index":1,"id":"second","type":"function","function":{"name":"look","arguments":"{"}},{"index":0,"id":"first","type":"function","function":{"name":"lookup","arguments":"{}"}}]}}]}`,
			`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"function":{"name":"up","arguments":"}"}}]},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":3,"total_tokens":13}}`,
			`[DONE]`,
		} {
			_, _ = fmt.Fprintf(writer, "data: %s\n\n", chunk)
		}
	}))
	defer server.Close()
	zero := float32(0)
	client := newModelClient(ChatModelConfig{BaseURL: server.URL + "/proxy/v2/", Model: "fixture", APIKey: "fixture-key", Temperature: &zero, MaxTokens: new(20)})
	var text string
	response, err := client.stream(t.Context(), []ModelMessage{
		{Role: "user", Content: "查数据"},
		{Role: "assistant", Calls: []ModelCall{{ID: "previous", Name: "lookup", Arguments: "{}"}}},
		{Role: "tool", ToolCallID: "previous", Content: "found"},
	}, []ModelTool{{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}}, func(delta string) error { text += delta; return nil })
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := []ModelCall{{ID: "first", Name: "lookup", Arguments: "{}"}, {ID: "second", Name: "lookup", Arguments: "{}"}}
	if text != "先查。" || response.Message.Content != text || response.Reasoning != "我需要先查。" ||
		!reflect.DeepEqual(response.Message.Calls, wantCalls) ||
		response.Usage == nil || *response.Usage != (ModelUsage{PromptTokens: 10, CompletionTokens: 3}) {
		t.Fatalf("unexpected stream result: %+v (%q)", response, text)
	}
}

func TestModelRequestOmitsImplicitOutputLimit(t *testing.T) {
	client := newModelClient(ChatModelConfig{Model: "fixture"})
	encoded, err := json.Marshal(client.request([]ModelMessage{{Role: "user", Content: "question"}}, nil))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["max_tokens"] != nil || fields["max_completion_tokens"] != nil {
		t.Fatalf("unexpected output limit: %s", encoded)
	}
}

func TestNativeModelClientDiscardsIncompleteToolStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, "data: {\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call\",\"type\":\"function\",\"function\":{\"name\":\"lookup\",\"arguments\":\"{}\"}}]}}]}\n\n")
	}))
	defer server.Close()
	client := newModelClient(ChatModelConfig{BaseURL: server.URL, Model: "fixture"})
	result, err := client.stream(t.Context(), []ModelMessage{{Role: "user", Content: "test"}}, nil, nil)
	if err == nil || len(result.Message.Calls) != 0 {
		t.Fatalf("incomplete call escaped: %+v, %v", result, err)
	}
}

func TestProbeRejectsResponseWithoutPrimaryChoice(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(writer, `{"choices":[{"index":1,"message":{"role":"assistant","content":"not primary"}}]}`)
	}))
	defer server.Close()
	if _, err := Probe(t.Context(), &chatmodel.Resolved{BaseURL: server.URL, Model: "fixture"}); err == nil {
		t.Fatal("probe reported success without the primary model choice")
	}
}
