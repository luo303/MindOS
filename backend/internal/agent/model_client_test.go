package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/luo303/mindos/backend/internal/chatmodel"
)

func TestNativeStreamsReasoningBeforeModelTurnEnds(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	firstDelivered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, "data: {\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"  先核对\"}}]}\n\n")
		writer.(http.Flusher).Flush()
		// 如果等待轮次结束才下发思考，模型不会发送第二块或完成信号。
		select {
		case <-firstDelivered:
		case <-request.Context().Done():
			return
		}
		for _, chunk := range []string{
			`{"choices":[{"index":0,"delta":{"reasoning_content":" \n"}}]}`,
			`{"choices":[{"index":0,"delta":{"reasoning_content":"再复核结果。 "}}]}`,
			`{"choices":[{"index":0,"delta":{"content":"这是回答。"},"finish_reason":"stop"}]}`,
			`[DONE]`,
		} {
			_, _ = fmt.Fprintf(writer, "data: %s\n\n", chunk)
		}
	}))
	defer server.Close()
	client := newModelClient(ChatModelConfig{BaseURL: server.URL, Model: "fixture"})
	runner := &Native{limits: DefaultLimits(), registry: NewRegistry(), stream: client.stream}
	var events []ToolProgress
	var answer string
	ctx = WithProgress(ctx, func(event ToolProgress) error {
		if event.Kind == "thinking_delta" && len(events) == 0 {
			close(firstDelivered)
		}
		events = append(events, event)
		return nil
	})
	state, result, err := runner.Run(ctx, []HistoryMessage{{Role: "user", Content: "测试"}}, Journal{}, func(text string) error {
		answer += text
		return nil
	})
	if err != nil || result == nil || result.Answer != "这是回答。" || answer != result.Answer {
		t.Fatalf("answer delta=%q result=%+v error=%v", answer, result, err)
	}
	wantKinds := []string{"thinking_delta", "thinking_delta", "thinking_delta", "thinking"}
	wantTexts := []string{"先核对", " \n", "再复核结果。 ", "先核对 \n再复核结果。"}
	if len(events) != len(wantKinds) {
		t.Fatalf("events = %+v", events)
	}
	for index, event := range events {
		if event.Kind != wantKinds[index] || event.Text != wantTexts[index] || event.Iteration != 1 || event.Source != TraceSourceReasoning {
			t.Fatalf("event[%d] = %+v", index, event)
		}
	}
	if len(state.Trace) != 1 || state.Trace[0].Text != "先核对 \n再复核结果。" {
		t.Fatalf("trace = %+v", state.Trace)
	}
}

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
	}, []ModelTool{{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}}, func(delta ModelDelta) error { text += delta.Content; return nil })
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
