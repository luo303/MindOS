package chat

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRawJSONMarshalsAsJSON(t *testing.T) {
	cases := []struct {
		name string
		raw  RawJSON
		want string
	}{
		{name: "array", raw: RawJSON(`[{"n":1,"chunk_id":2}]`), want: `{"citations":[{"n":1,"chunk_id":2}]}`},
		{name: "empty", raw: nil, want: `{"citations":[]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(struct {
				Citations RawJSON `json:"citations"`
			}{Citations: tc.raw})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(data) != tc.want {
				t.Errorf("json = %s, want %s", data, tc.want)
			}
		})
	}
}

func TestRawJSONRejectsInvalid(t *testing.T) {
	if _, err := json.Marshal(RawJSON(`{not json}`)); err == nil {
		t.Fatal("expected invalid raw json to error")
	} else if !strings.Contains(err.Error(), "invalid raw json") {
		t.Fatalf("error = %v, want invalid raw json", err)
	}
}

func TestNullableJSONWritesNullWhenEmpty(t *testing.T) {
	value, err := NullableJSON(nil).Value()
	if err != nil || value != nil {
		t.Fatalf("empty value = %v, err = %v, want nil", value, err)
	}
	value, err = NullableJSON(`{"rounds":1}`).Value()
	if err != nil || value != `{"rounds":1}` {
		t.Fatalf("value = %v, err = %v", value, err)
	}
}

func TestNullableJSONScan(t *testing.T) {
	var trace NullableJSON
	if err := trace.Scan(nil); err != nil || trace != nil {
		t.Fatalf("scan nil = %q, err = %v", trace, err)
	}
	if err := trace.Scan([]byte(`{"rounds":2}`)); err != nil || string(trace) != `{"rounds":2}` {
		t.Fatalf("scan bytes = %q, err = %v", trace, err)
	}
	if err := trace.Scan(`{"rounds":3}`); err != nil || string(trace) != `{"rounds":3}` {
		t.Fatalf("scan string = %q, err = %v", trace, err)
	}
}

func TestMessageTraceOmitsEmptyAndMarshalsJSON(t *testing.T) {
	empty, err := json.Marshal(Message{ID: 1, Role: RoleAssistant})
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	if strings.Contains(string(empty), `"trace"`) {
		t.Fatalf("empty trace should be omitted: %s", empty)
	}

	withTrace, err := json.Marshal(Message{ID: 2, Role: RoleAssistant,
		Trace: NullableJSON(`{"rounds":2,"tool_calls":3,"items":[]}`)})
	if err != nil {
		t.Fatalf("marshal trace: %v", err)
	}
	if !strings.Contains(string(withTrace), `"trace":{"rounds":2`) {
		t.Fatalf("trace is not a JSON object: %s", withTrace)
	}
	if strings.Contains(string(withTrace), "eyJ") {
		t.Fatalf("trace looks like base64: %s", withTrace)
	}
}

func TestMessageCitationsJSONIsArray(t *testing.T) {
	msg := Message{
		ID:        1,
		Role:      RoleAssistant,
		Content:   "见 [1]",
		Citations: RawJSON(`[{"n":1,"chunk_id":2,"document_id":3,"seq":0,"title":"文档"}]`),
	}
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, `"citations":[{`) {
		t.Fatalf("citations is not a JSON array: %s", body)
	}
	if strings.Contains(body, "eyJ") {
		t.Fatalf("citations looks like base64: %s", body)
	}
}

func TestApprovalDecisionsAcceptTwentyFourItems(t *testing.T) {
	decisions := make([]BatchDecision, 24)
	for i := range decisions {
		decisions[i] = BatchDecision{ApprovalID: int64(i + 1), Decision: "approve"}
	}
	if _, err := decisionsByID(decisions); err != nil {
		t.Fatalf("24 decisions rejected: %v", err)
	}
	if _, err := decisionsByID(append(decisions, BatchDecision{ApprovalID: 25, Decision: "approve"})); err == nil {
		t.Fatal("25 decisions accepted")
	}
}
