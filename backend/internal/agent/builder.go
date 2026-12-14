package agent

import (
	"context"
	"encoding/json"

	"github.com/luo303/mindos/backend/internal/chatmodel"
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
	retriever        Retriever
	sqlRunner        SQLRunner
	todos            *todo.Service
	limits           Limits
	maxResults       int
	memory           MemorySearch
	visibleChunks    func(context.Context, int64, []int64) ([]int64, error)
	externalPrepare  ExternalPrepare
	externalValidate func(json.RawMessage, json.RawMessage) (json.RawMessage, error)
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

// Build 装配本次运行允许使用的工具。恢复时会重新应用当前账号策略。
func (builder *Builder) Build(target *chatmodel.Resolved, meta RunMeta, registry *Registry, question string, onHits func([]Numbered)) Runner {
	client := newModelClient(FromResolved(target, 0))
	limits := builder.limits
	if target.ContextWindow != nil {
		modelWindow := int64(*target.ContextWindow)
		if modelWindow < limits.ContextWindow {
			limits.OutputReserve = limits.OutputReserve * modelWindow / limits.ContextWindow
			limits.ContextMargin = limits.ContextMargin * modelWindow / limits.ContextWindow
		}
		limits.ContextWindow = modelWindow
	}
	runner := &Native{stream: client.stream, registry: registry, audits: &auditLog{}, limits: limits}
	if target.MaxTokens != nil {
		runner.maxOutput = int64(*target.MaxTokens)
	}
	runner.modelIdentity = modelIdentity(target)
	if builder.visibleChunks != nil {
		runner.visibleChunks = func(ctx context.Context, ids []int64) ([]int64, error) {
			return builder.visibleChunks(ctx, meta.OwnerID, ids)
		}
	}
	canWrite := builder.todos != nil && meta.ConversationID > 0 && meta.CheckpointID != ""
	runner.instruction = lorePrompt(builder.sqlRunner != nil, builder.todos != nil, canWrite)
	if builder.retriever != nil {
		runner.tools = append(runner.tools, withSummary(readTool("search_knowledge", "查文档或笔记正文，返回片段和引用编号 n；空数组仅表示本次未命中。",
			`{"query":{"type":"string","description":"用原文可能出现的实体名、主题词或标题"},"limit":{"type":"integer","description":"默认 5，最多 10"}}`, []string{"query"},
			func(ctx context.Context, input searchInput) ([]searchOutput, error) {
				return searchKnowledge(ctx, input, builder.retriever, meta.OwnerID, registry, builder.maxResults, onHits)
			}), summarizeSearchKnowledge))
	}
	if builder.sqlRunner != nil {
		runner.tools = append(runner.tools, withSummary(readTool("query_knowledge", sqlToolDescription,
			`{"sql":{"type":"string","description":"单条只读查询，显式选择允许的列"}}`, []string{"sql"},
			func(ctx context.Context, input sqlInput) (sqlOutput, error) {
				return queryKnowledge(ctx, input, builder.sqlRunner, meta.OwnerID, runner.audits)
			}), summarizeQueryKnowledge))
	}
	if builder.memory != nil && meta.MemoryEnabled && meta.ConversationID > 0 {
		runner.visibleMemories = func(ctx context.Context, ids []int64) (map[int64]int, error) {
			return builder.memory.VisibleMemoryVersions(ctx, meta.OwnerID, ids)
		}
		runner.instruction += memoryToolInstruction
		runner.tools = append(runner.tools, withSummary(readTool("search_memory", "按需查当前用户确认或自动保存的跨会话记忆，不查原始聊天记录。",
			`{"query":{"type":"string","description":"默认检索当前用户问题，仅在需要时补充简短关键词"},"limit":{"type":"integer","description":"默认 6，最多 10"}}`, nil,
			func(ctx context.Context, input memorySearchInput) ([]MemoryHit, error) {
				return searchMemories(ctx, input, builder.memory, meta.OwnerID, meta.ConversationID, question)
			}), summarizeSearchMemory))
	}
	if builder.todos != nil {
		runner.tools = append(runner.tools, withSummary(readTool("list_todos", "查看当前用户的待办，返回 ID 和进度。有限列表不代表全量。",
			`{"status":{"type":"string","enum":["open","in_progress","done","cancelled"]},"limit":{"type":"integer","description":"默认 10，最多 20"}}`, nil,
			func(ctx context.Context, input listTodosInput) ([]todoOutput, error) {
				return listTodos(ctx, input, builder.todos, meta.OwnerID)
			}), summarizeListTodos))
	}
	if canWrite {
		runner.tools = append(runner.tools, todoWriteTools(builder.todos, meta.OwnerID)...)
	}
	builder.addExternalTools(runner, meta)
	return runner
}
