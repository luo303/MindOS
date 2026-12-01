package agent

import (
	"context"

	"github.com/luo303/mindos/backend/internal/todo"
)

// HistoryMessage 是已发生的一条会话消息。
type HistoryMessage struct {
	Role           string // system | user | assistant
	Content        string
	MemoryDefaults bool
}

// Runner 是聊天编排使用的原生执行体。暂停返回快照，恢复沿同一循环继续。
type Runner interface {
	Run(context.Context, []HistoryMessage, Journal, func(string) error) (*State, *Result, error)
	Resume(context.Context, *State, Journal, func(string) error) (*Result, error)
}

// Builder 为每个请求构造执行体；引用编号表不能在请求间共享。
type Builder struct {
	retriever     Retriever
	sqlRunner     SQLRunner
	todos         *todo.Service
	limits        Limits
	maxResults    int
	memory        MemorySearch
	visibleChunks func(context.Context, int64, []int64) ([]int64, error)
}

// WithMemorySearch 在启动装配阶段注入独立的跨会话记忆检索。
func (b *Builder) WithMemorySearch(reader MemorySearch) *Builder {
	b.memory = reader
	return b
}

// WithChunkVisibility 注入 PG 中的分块可见性校验，恢复时不依赖 ES 的索引延迟。
func (b *Builder) WithChunkVisibility(check func(context.Context, int64, []int64) ([]int64, error)) *Builder {
	b.visibleChunks = check
	return b
}

// NewBuilder 组装工具依赖；SQL 和待办服务未配置时不注册相应工具。
func NewBuilder(retriever Retriever, sqlRunner SQLRunner, todos *todo.Service, limits Limits, maxResults int) *Builder {
	if maxResults <= 0 {
		maxResults = 8
	}
	return &Builder{retriever: retriever, sqlRunner: sqlRunner, todos: todos, limits: limits, maxResults: min(maxResults, maxToolLimit)}
}
