package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/chatmodel"
)

// fakeEmitter 记录事件顺序。断言顺序比断言单条内容更重要：
// verdict 先于 citation 是前端状态机的前提。
const testOwner int64 = 7

type fakeEmitter struct {
	events []string
	// payloads 按事件类型各留一份，方便查字段。
	verdicts  []string
	citations []CitationItem
	errors    []string
	deltas    strings.Builder
	doneCalls int
	done      DonePayload
	failDelta bool
}

func (e *fakeEmitter) Retrieval(items []RetrievalItem) error {
	e.events = append(e.events, "retrieval")
	return nil
}

func (e *fakeEmitter) AgentStatus(progress agent.ToolProgress) error {
	e.events = append(e.events, progress.Kind)
	return nil
}

func (e *fakeEmitter) Delta(text string) error {
	if e.failDelta {
		return errors.New("client gone")
	}
	e.events = append(e.events, "delta")
	e.deltas.WriteString(text)
	return nil
}

func (e *fakeEmitter) Verdict(status, reason string) error {
	e.events = append(e.events, "verdict")
	e.verdicts = append(e.verdicts, status+"|"+reason)
	return nil
}

func (e *fakeEmitter) Citation(items []CitationItem) error {
	e.events = append(e.events, "citation")
	e.citations = items
	return nil
}

func (e *fakeEmitter) Done(payload DonePayload) error {
	e.events = append(e.events, "done")
	e.doneCalls++
	e.done = payload
	return nil
}

func (e *fakeEmitter) Error(code, message string, retryable bool) error {
	e.events = append(e.events, "error")
	e.errors = append(e.errors, code)
	return nil
}

func (e *fakeEmitter) order() string { return strings.Join(e.events, ">") }

type fakeResolver struct {
	resolved *chatmodel.Resolved
	err      error
	touched  int
}

func (f *fakeResolver) Resolve(_ context.Context, _ int64, _ *int64) (*chatmodel.Resolved, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.resolved, nil
}

func (f *fakeResolver) Touch(_ context.Context, _, _ int64) error {
	f.touched++
	return nil
}

type fakeRunStore struct {
	runs []*Run
	err  error
}

func (f *fakeRunStore) Create(_ context.Context, run *Run) error {
	if f.err != nil {
		return f.err
	}
	run.ID = int64(len(f.runs) + 1)
	f.runs = append(f.runs, run)
	return nil
}

// fakeRunner 模拟一次 ReAct run：模型可以决定先"检索"（登记一条命中并回调），
// 再流式输出正文。检索 0 次或 1 次都覆盖得到。
type fakeRunner struct {
	answer   string
	partial  string
	err      error
	hit      *agent.Hit
	registry *agent.Registry
	onHits   func([]agent.Numbered)
	// state 用来模拟运行中的断点状态；nil 表示没有过程项可收尾。
	state *agent.State
	// gotHistory 记录服务层传进来的历史 + 当前问题，用来断言多轮拼接。
	gotHistory []agent.HistoryMessage
}

func (f *fakeRunner) Run(_ context.Context, history []agent.HistoryMessage, _ agent.Journal, onDelta func(string) error) (*agent.State, *agent.Result, error) {
	f.gotHistory = history
	if f.partial != "" {
		if err := onDelta(f.partial); err != nil {
			return f.state, nil, err
		}
	}
	if f.err != nil {
		return f.state, nil, f.err
	}
	if f.hit != nil {
		numbered := f.registry.Register([]agent.Hit{*f.hit})
		if f.onHits != nil {
			f.onHits(numbered)
		}
	}

	// 切成两段推送：只推一段测不出"多 delta 累积是否正确"。
	mid := len([]rune(f.answer)) / 2
	runes := []rune(f.answer)
	for _, part := range []string{string(runes[:mid]), string(runes[mid:])} {
		if part == "" {
			continue
		}
		if err := onDelta(part); err != nil {
			return nil, nil, err
		}
	}
	return f.state, &agent.Result{
		Answer:           f.answer,
		PromptTokens:     100,
		CompletionTokens: 20,
	}, nil
}

func (*fakeRunner) Resume(context.Context, *agent.State, agent.Journal, func(string) error) (*agent.Result, error) {
	return nil, errors.New("unexpected resume")
}

type fakeBuilder struct {
	runner *fakeRunner
	calls  int
	// gotOwner 断言问答执行体也带上了当前用户（工具检索要用它）。
	gotOwner int64
}

func (b *fakeBuilder) Build(_ *chatmodel.Resolved, meta agent.RunMeta, registry *agent.Registry, _ string, onHits func([]agent.Numbered)) agent.Runner {
	b.gotOwner = meta.OwnerID
	b.calls++
	b.runner.registry = registry
	b.runner.onHits = onHits
	return b.runner
}

// testDeps 把可选的替身收成一个结构体：调用处只写关心的那几项。
type testDeps struct {
	models  *fakeResolver
	runs    *fakeRunStore
	builder *fakeBuilder
}

func newTestService(t *testing.T, opts testDeps) *Service {
	t.Helper()
	if opts.models == nil {
		opts.models = &fakeResolver{resolved: &chatmodel.Resolved{ID: 1, Model: "spark-x2.6", BaseURL: "https://x/v2"}}
	}
	if opts.runs == nil {
		opts.runs = &fakeRunStore{}
	}
	return NewService(opts.models, opts.runs, opts.builder, nil, nil, nil, nil)
}
