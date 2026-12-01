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

// Limits 是一次问答的硬上限（AGENTS 的三重预算：步数、token、超时）。
//
// 超时不在这个结构体里：单次模型调用由 模型客户端的 Timeout 控制；
// 而 ctx 会一路传到模型调用，不需要第二处配置。
type Limits struct {
	// MaxToolCalls 是工具调用次数上限。模型收到"工具失败"通常会收手。
	MaxToolCalls int
	// MaxIterations 是 ChatModel 生成轮数上限，比工具次数多留两轮给收尾。
	MaxIterations int
	// MaxTokens 是提示 + 补全的累计上限，<=0 表示不限。
	MaxTokens int64
}

// DefaultLimits 返回产品级的默认预算。
//
// 这些值刻意不做成配置项：它们不是部署差异，而是产品约束。
// 做成配置只会让人以为可以放开，然后某天收到一张意外的账单。
func DefaultLimits() Limits {
	return Limits{MaxToolCalls: 12, MaxIterations: 20, MaxTokens: 120000}
}

// ErrBudgetExceeded 表示本次问答消耗的 token 超过上限。
var ErrBudgetExceeded = errors.New("token budget exceeded")

// Result 是一次问答的产出。
type Result struct {
	Answer           string
	ToolCalls        int
	PromptTokens     int64
	CompletionTokens int64
	// Hits 是本次 run 登记过的全部片段（含编号），按登记顺序。
	//
	// 带上它而不是让调用方再去问 registry：一次问答的片段与答案是一体的，
	// 分两处取很容易出现"答案用 A 批片段、引用列表却是 B 批"的错位。
	Hits []Numbered
	// SQLAudits 是本次 run 的 SQL 调用审计（可能为空）。
	SQLAudits []SQLAudit
}
