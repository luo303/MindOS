package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/httpx"
)

func hitFixture() *agent.Hit {
	return &agent.Hit{
		DocumentID: 1, ChunkID: 42, Seq: 3, Title: "EasyV 多端",
		Content: "同步靠 WebSocket 推送", StartOffset: 10, EndOffset: 30,
		Similarity: 0.72, RRFScore: 0.03,
	}
}

func TestAskRejectsEmptyQuestion(t *testing.T) {
	svc := newTestService(t, testDeps{})
	if err := svc.Ask(context.Background(), testOwner, AskInput{Question: "   "}, &fakeEmitter{}); !errors.Is(err, ErrEmptyQuestion) {
		t.Fatalf("err = %v, want ErrEmptyQuestion", err)
	}
}

func TestAskRejectsLongQuestion(t *testing.T) {
	svc := newTestService(t, testDeps{})
	long := strings.Repeat("问", 4001)
	if err := svc.Ask(context.Background(), testOwner, AskInput{Question: long}, &fakeEmitter{}); !errors.Is(err, ErrQuestionTooLong) {
		t.Fatalf("err = %v, want ErrQuestionTooLong", err)
	}
}

func TestValidateQuestionAccepts4000Characters(t *testing.T) {
	question := strings.Repeat("问", 3999) + "🙂"
	if got, err := validateQuestion(" " + question + " "); err != nil || got != question {
		t.Fatalf("validateQuestion: matched=%t, err=%v", got == question, err)
	}
}

func TestAskAnswersWithCitations(t *testing.T) {
	builder := &fakeBuilder{runner: &fakeRunner{
		answer: "靠 WebSocket 推送 [1]。",
		hit:    hitFixture(),
	}}
	runs := &fakeRunStore{}
	svc := newTestService(t, testDeps{runs: runs, builder: builder})

	emit := &fakeEmitter{}
	if err := svc.Ask(context.Background(), testOwner, AskInput{Question: "多端怎么同步"}, emit); err != nil {
		t.Fatalf("Ask: %v", err)
	}

	// 检索是模型在 run 里触发的：先 retrieval，再有正文。
	if !strings.HasPrefix(emit.order(), "retrieval>") {
		t.Fatalf("event order = %s", emit.order())
	}
	if !strings.HasSuffix(emit.order(), "done") {
		t.Fatalf("event order = %s", emit.order())
	}
	// verdict 必须先于 citation。
	order := emit.order()
	if strings.Index(order, "verdict") > strings.Index(order, "citation") {
		t.Fatalf("citation arrived before verdict: %s", order)
	}
	if emit.verdicts[0] != VerdictAnswered+"|" {
		t.Errorf("verdict = %v", emit.verdicts)
	}
	if len(emit.citations) != 1 || emit.citations[0].ChunkID != 42 {
		t.Fatalf("citations = %+v", emit.citations)
	}
	if emit.citations[0].StartOffset != 10 {
		t.Errorf("offset not carried through: %+v", emit.citations[0])
	}

	if len(runs.runs) != 1 {
		t.Fatalf("runs = %d, want 1", len(runs.runs))
	}
	saved := runs.runs[0]
	if saved.Verdict != VerdictAnswered || !strings.Contains(saved.Answer, "[1]") {
		t.Errorf("saved run = %+v", saved)
	}
	if string(saved.Citations) == "[]" {
		t.Error("citations should be persisted")
	}
	if string(saved.Retrieved) == "[]" {
		t.Error("retrieved hits should be persisted")
	}
	if saved.PromptTokens != 100 || saved.CompletionTokens != 20 {
		t.Errorf("usage = %d/%d", saved.PromptTokens, saved.CompletionTokens)
	}
}

// 没有引用不再撤回：模型说了什么就展示什么。
func TestAskWithoutCitationsKeepsAnswer(t *testing.T) {
	builder := &fakeBuilder{runner: &fakeRunner{
		answer: "多端共享靠 WebSocket 推送。",
		hit:    hitFixture(),
	}}
	runs := &fakeRunStore{}
	svc := newTestService(t, testDeps{runs: runs, builder: builder})

	emit := &fakeEmitter{}
	if err := svc.Ask(context.Background(), testOwner, AskInput{Question: "多端怎么同步"}, emit); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if emit.verdicts[0] != VerdictAnswered+"|" {
		t.Fatalf("verdict = %v", emit.verdicts)
	}
	for _, e := range emit.events {
		if e == "citation" {
			t.Fatalf("citation must not be emitted without [n]: %s", emit.order())
		}
	}
	saved := runs.runs[0]
	if saved.Answer != "多端共享靠 WebSocket 推送。" {
		t.Errorf("answer was modified: %q", saved.Answer)
	}
}

// 引用了没有登记过的编号：不发这条 citation，正文原样保留。
func TestAskIgnoresUnknownCitation(t *testing.T) {
	builder := &fakeBuilder{runner: &fakeRunner{
		answer: "结论见 [7]。",
		hit:    hitFixture(),
	}}
	runs := &fakeRunStore{}
	svc := newTestService(t, testDeps{runs: runs, builder: builder})

	emit := &fakeEmitter{}
	if err := svc.Ask(context.Background(), testOwner, AskInput{Question: "q"}, emit); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	for _, e := range emit.events {
		if e == "citation" {
			t.Fatalf("unknown citation must not be emitted: %s", emit.order())
		}
	}
	if runs.runs[0].Answer != "结论见 [7]。" {
		t.Errorf("answer was modified: %q", runs.runs[0].Answer)
	}
}

// 模型一次工具都没调：没有 retrieval、没有 citation，回答照常展示。
func TestAskWithoutRetrieval(t *testing.T) {
	builder := &fakeBuilder{runner: &fakeRunner{answer: "你好，我是 MindOS。"}}
	runs := &fakeRunStore{}
	svc := newTestService(t, testDeps{runs: runs, builder: builder})

	emit := &fakeEmitter{}
	if err := svc.Ask(context.Background(), testOwner, AskInput{Question: "你是谁"}, emit); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	for _, e := range emit.events {
		if e == "retrieval" || e == "citation" {
			t.Fatalf("no tool call should produce no retrieval/citation: %s", emit.order())
		}
	}
	if string(runs.runs[0].Retrieved) != "[]" {
		t.Errorf("retrieved = %s, want []", runs.runs[0].Retrieved)
	}
}

func TestAskRecordsFailure(t *testing.T) {
	builder := &fakeBuilder{runner: &fakeRunner{err: context.DeadlineExceeded}}
	runs := &fakeRunStore{}
	svc := newTestService(t, testDeps{runs: runs, builder: builder})

	emit := &fakeEmitter{}
	if err := svc.Ask(context.Background(), testOwner, AskInput{Question: "q"}, emit); err != nil {
		// 已经开始推事件，Ask 必须返回 nil：状态码已经发出去了。
		t.Fatalf("Ask should swallow post-stream errors, got %v", err)
	}
	if len(emit.errors) != 1 || emit.errors[0] != ReasonTimeout {
		t.Fatalf("errors = %v", emit.errors)
	}
	if len(runs.runs) != 1 || runs.runs[0].Verdict != VerdictFailed {
		t.Fatalf("failed run not recorded: %+v", runs.runs)
	}
	if runs.runs[0].ErrorCode == nil || *runs.runs[0].ErrorCode != ReasonTimeout {
		t.Errorf("error_code = %v", runs.runs[0].ErrorCode)
	}
}

func TestAskStopsWhenClientDisconnects(t *testing.T) {
	builder := &fakeBuilder{runner: &fakeRunner{answer: "一段比较长的回答 [1]，会被切成两半推送。", hit: hitFixture()}}
	svc := newTestService(t, testDeps{builder: builder})

	emit := &fakeEmitter{failDelta: true}
	if err := svc.Ask(context.Background(), testOwner, AskInput{Question: "q"}, emit); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	// 断开后仍然要落一行：那次调用已经产生了成本，账不能因为用户走了就不记。
	if emit.doneCalls != 1 {
		t.Errorf("done was emitted %d times", emit.doneCalls)
	}
}

func traceStateFixture() *agent.State {
	return &agent.State{
		Iterations: 2, ToolCalls: 1, ElapsedMS: 1500,
		Trace: []agent.TraceItem{
			{Kind: agent.TraceKindThinking, Iteration: 1, Source: agent.TraceSourceReasoning, Text: "先查待办"},
			{Kind: agent.TraceKindTool, Iteration: 1, Tool: "list_todos", Status: "ok", Summary: "没有待办"},
		},
	}
}

// 收尾的 done 事件带一份 trace 快照：前端断开前拿到就能直接展示。
func TestAskDoneCarriesTrace(t *testing.T) {
	builder := &fakeBuilder{runner: &fakeRunner{answer: "没有待办。", state: traceStateFixture()}}
	svc := newTestService(t, testDeps{builder: builder})

	emit := &fakeEmitter{}
	if err := svc.Ask(context.Background(), testOwner, AskInput{Question: "有任务吗"}, emit); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	trace := emit.done.Trace
	if trace == nil || trace.Rounds != 2 || trace.ToolCalls != 1 || trace.ElapsedMS != 1500 {
		t.Fatalf("done trace = %+v", trace)
	}
	if len(trace.Items) != 2 || trace.Items[0].Text != "先查待办" || trace.Items[1].Tool != "list_todos" {
		t.Fatalf("done trace items = %+v", trace.Items)
	}
}

// 失败轮次也要带回已发生的思考过程；正文照常按已推送内容保存。
func TestAskFailureDoneCarriesTrace(t *testing.T) {
	builder := &fakeBuilder{runner: &fakeRunner{partial: "部分回答。", err: context.DeadlineExceeded, state: traceStateFixture()}}
	svc := newTestService(t, testDeps{builder: builder})

	emit := &fakeEmitter{}
	if err := svc.Ask(context.Background(), testOwner, AskInput{Question: "q"}, emit); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if emit.deltas.String() != "部分回答。" {
		t.Fatalf("partial answer lost: %q", emit.deltas.String())
	}
	if len(emit.errors) != 1 || emit.errors[0] != ReasonTimeout {
		t.Fatalf("errors = %v", emit.errors)
	}
	if emit.done.Trace == nil || len(emit.done.Trace.Items) != 2 {
		t.Fatalf("failure done trace = %+v", emit.done.Trace)
	}
}

func TestParseCitations(t *testing.T) {
	cases := []struct {
		in   string
		want []int
	}{
		{"无引用", nil},
		{"结论 [1]。", []int{1}},
		{"先 [3] 再 [1]，又 [3]。", []int{1, 3}},
		{"多个来源 [1][3][2]", []int{1, 2, 3}},
		// 超过三位数字不当成引用：那是代码下标之类的东西。
		{"数组下标 a[1234]", nil},
		{"[0] 不是合法编号", nil},
	}
	for _, tc := range cases {
		got := parseCitations(tc.in)
		if len(got) != len(tc.want) {
			t.Errorf("parseCitations(%q) = %v, want %v", tc.in, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("parseCitations(%q) = %v, want %v", tc.in, got, tc.want)
				break
			}
		}
	}
}

func TestClassifyRunErrorPrefersVendorMessage(t *testing.T) {
	err := fmt.Errorf("model call: %w", chatmodel.VendorCallError(429, "quota exceeded for this billing cycle"))
	code, message, retryable := classifyRunError(err)
	if code != "model_rate_limited" || message != "quota exceeded for this billing cycle" || !retryable {
		t.Fatalf("classify = (%q, %q, %v)", code, message, retryable)
	}
	if detail := errorDetail(err); detail != "model_rate_limited (upstream HTTP 429)" {
		t.Fatalf("unexpected diagnostic: %q", detail)
	}
}

func TestClassifyRunErrorVendorAuthWithoutMessage(t *testing.T) {
	err := fmt.Errorf("model call: %w", chatmodel.VendorCallError(401, ""))
	code, message, retryable := classifyRunError(err)
	if code != "model_auth_failed" || message == "" || retryable {
		t.Fatalf("classify = (%q, %q, %v)", code, message, retryable)
	}
}

func TestModelErrorBeforeSSEStarts(t *testing.T) {
	err := mapAskError(chatmodel.VendorCallError(401, "API Key has expired"))
	var appErr *httpx.Error
	if !errors.As(err, &appErr) || appErr.Code != "UPSTREAM_FAILED" || appErr.HTTPStatus != 502 || appErr.Message != "API Key has expired" {
		t.Fatalf("unexpected HTTP error: %+v", appErr)
	}
}

func TestErrorDetailDoesNotExposeInternalError(t *testing.T) {
	if detail := errorDetail(errors.New("checkpoint query failed: SELECT private_data")); detail != "" {
		t.Fatalf("unexpected diagnostic: %q", detail)
	}
}

func TestApprovalSnapshotRejectsOversizedState(t *testing.T) {
	if _, err := encodeBatchState(&agent.State{Answer: strings.Repeat("x", 4<<20)}); !errors.Is(err, agent.ErrBudgetExceeded) {
		t.Fatalf("oversized snapshot accepted: %v", err)
	}
	if data, err := encodeBatchState(&agent.State{Version: 1}); err != nil || len(data) == 0 {
		t.Fatalf("normal snapshot rejected: %v", err)
	}
}
