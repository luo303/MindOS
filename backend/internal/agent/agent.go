// Package agent 提供原生问答运行时、工具与预算。
package agent

import (
	"context"
	"errors"
)

// Retriever 是 agent 需要的全部检索能力。
//
// 定义在这里而不是复用 knowledge.Searcher：接口属于调用方，agent 不该
// 为了一个方法把自己绑到知识模块的类型上。适配发生在 cmd/server。
type Retriever interface {
	// Search 只在该拥有者的知识库里检索。
	// owner 由调用方按请求传入，不能存在 agent 实例上（Builder 是共享的）。
	Search(ctx context.Context, ownerID int64, query string, limit int) ([]Hit, error)
}

// Limits applies to each Lore run, including its approval continuations.
type Limits struct {
	MaxToolCalls  int
	MaxIterations int
	ContextWindow int64
	OutputReserve int64
	ContextMargin int64
}

const (
	MaxToolCalls         = 24
	DefaultMaxSteps      = 30
	DefaultContextWindow = 128000
	DefaultOutputReserve = 8192
	DefaultContextMargin = 6400
)

func DefaultLimits() Limits {
	return Limits{MaxToolCalls: MaxToolCalls, MaxIterations: DefaultMaxSteps,
		ContextWindow: DefaultContextWindow, OutputReserve: DefaultOutputReserve, ContextMargin: DefaultContextMargin}
}

var (
	ErrBudgetExceeded        = errors.New("agent execution budget exceeded")
	ErrContextWindowExceeded = errors.New("model context window exceeded")
)

// Result 是一次问答的产出。
type Result struct {
	Answer           string
	ToolCalls        int
	PromptTokens     int64
	CompletionTokens int64
	// SQLAudits 是本次 run 的 SQL 调用审计（可能为空）。
	SQLAudits []SQLAudit
}
