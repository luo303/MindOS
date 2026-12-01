package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Native 执行一个有界模型循环；每次问答或恢复使用独立实例。
type Native struct {
	stream          func(context.Context, []ModelMessage, []ModelTool, int, func(string) error) (ModelTurn, error)
	limits          Limits
	registry        *Registry
	audits          *auditLog
	tools           []runtimeTool
	instruction     string
	modelIdentity   string
	visibleChunks   func(context.Context, []int64) ([]int64, error)
	visibleMemories func(context.Context, []int64) (map[int64]int, error)
}

type runtimeTool struct {
	definition ModelTool
	read       func(context.Context, string) (string, error)
	propose    func(string) (*Proposal, error)
	write      func(context.Context, json.RawMessage, int64) (string, error)
}

// Proposal 是通过静态校验、尚未执行的写请求。
type Proposal struct {
	Arguments json.RawMessage
	Summary   string
	Version   int
}

// Step 对应一条模型工具调用。只有持久化认领可以填入审批编号和决定。
type Step struct {
	Call       ModelCall
	Ordinal    int
	Proposal   *Proposal `json:",omitempty"`
	Invalid    string    `json:",omitempty"`
	ApprovalID int64     `json:",omitempty"`
	Decision   string    `json:",omitempty"`
}

// State 是版本化快照，不含凭证、客户端或工具执行函数。
type State struct {
	Version          int
	ModelIdentity    string
	LastCitation     int
	Question         string
	Messages         []ModelMessage
	Steps            []Step
	Cursor           int
	Answer           string
	Iterations       int
	ToolCalls        int
	PromptTokens     int64
	CompletionTokens int64
	Hits             []Numbered
	SQLAudits        []SQLAudit
	Complete         bool
}

// Proposals 返回当前模型响应中所有需要用户决定的有效写步骤。
func (state *State) Proposals() []Step {
	var proposed []Step
	for _, step := range state.Steps {
		if step.Proposal != nil {
			proposed = append(proposed, step)
		}
	}
	return proposed
}

// ToolResult 只把适合模型阅读的结果写回；审计不复制 Content。
type ToolResult struct {
	Content   string
	Outcome   string
	LatencyMS int64
}

// Journal 由宿主提供短事务边界。Commit 必须调用 execute 恰好一次；
// 对已批准的写入，execute 与游标/结果/审计必须使用同一事务。
// 读工具在事务外完成，闭包只将其结果追加到状态。
type Journal struct {
	Commit func(ctx context.Context, state *State, step Step, execute func(context.Context) (ToolResult, error)) error
	Save   func(context.Context, *State) error
}

// Run 从构建好的会话上下文开始；result 为 nil 且无错误表示等待审批。
func (runner *Native) Run(ctx context.Context, history []HistoryMessage, journal Journal, emit func(string) error) (*State, *Result, error) {
	state := &State{Version: 1, ModelIdentity: runner.modelIdentity, Messages: []ModelMessage{{Role: "system", Content: runner.instruction}}}
	for _, message := range history {
		state.Messages = append(state.Messages, ModelMessage{Role: message.Role, Content: message.Content, MemoryDefaults: message.MemoryDefaults})
		if message.Role == "user" {
			state.Question = message.Content
		}
	}
	result, err := runner.loop(ctx, state, journal, emit)
	return state, result, err
}

// Resume 从已认领快照回到同一个循环；不再次生成或执行已经提交的步骤。
func (runner *Native) Resume(ctx context.Context, state *State, journal Journal, emit func(string) error) (*Result, error) {
	if state.Version != 1 || state.Cursor < 0 || state.Cursor > len(state.Steps) || state.Iterations < 1 || len(state.Messages) < 2 {
		return nil, errors.New("invalid agent checkpoint")
	}
	if err := runner.refreshContext(ctx, state); err != nil {
		return nil, err
	}
	for _, audit := range state.SQLAudits {
		if runner.audits != nil {
			runner.audits.add(audit)
		}
	}
	return runner.loop(ctx, state, journal, emit)
}

func (runner *Native) loop(ctx context.Context, state *State, journal Journal, emit func(string) error) (*Result, error) {
	definitions := make([]ModelTool, 0, len(runner.tools))
	registry := make(map[string]runtimeTool, len(runner.tools))
	for _, entry := range runner.tools {
		definitions = append(definitions, entry.definition)
		registry[entry.definition.Name] = entry
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if state.Complete {
			return &Result{Answer: state.Answer, ToolCalls: state.ToolCalls, PromptTokens: state.PromptTokens,
				CompletionTokens: state.CompletionTokens, Hits: state.Hits, SQLAudits: state.SQLAudits}, nil
		}
		if state.Cursor < len(state.Steps) {
			step := state.Steps[state.Cursor]
			if step.Proposal != nil && step.ApprovalID == 0 {
				return nil, nil
			}
			if err := runner.execute(ctx, state, step, registry[step.Call.Name], journal); err != nil {
				return nil, err
			}
			continue
		}
		if state.Iterations >= runner.limits.MaxIterations {
			return nil, ErrBudgetExceeded
		}
		outputLimit := 0
		if runner.limits.MaxTokens > 0 {
			remaining := runner.limits.MaxTokens - state.PromptTokens - state.CompletionTokens - estimateMessages(state.Messages, definitions)
			if remaining <= 0 {
				return nil, ErrBudgetExceeded
			}
			outputLimit = int(remaining)
		}
		state.Iterations++
		if journal.Save != nil {
			// 保存尝试次数，避免反复重启绕过最大模型轮数。
			if err := journal.Save(ctx, state); err != nil {
				return nil, err
			}
		}
		turn, err := runner.stream(ctx, state.Messages, definitions, outputLimit, emit)
		if err != nil {
			return nil, err
		}
		usage := turn.Usage
		if usage == nil {
			usage = &ModelUsage{PromptTokens: estimateMessages(state.Messages, definitions), CompletionTokens: estimateMessages([]ModelMessage{turn.Message}, nil)}
		}
		state.PromptTokens += usage.PromptTokens
		state.CompletionTokens += usage.CompletionTokens
		state.Answer += turn.Message.Content
		state.Messages = append(state.Messages, turn.Message)
		if runner.limits.MaxTokens > 0 && state.PromptTokens+state.CompletionTokens >= runner.limits.MaxTokens ||
			len(turn.Message.Calls) > runner.limits.MaxToolCalls-state.ToolCalls {
			if journal.Save != nil {
				if err := journal.Save(ctx, state); err != nil {
					return nil, err
				}
			}
			return nil, ErrBudgetExceeded
		}
		state.Cursor = 0
		state.Steps = nil
		state.Complete = len(turn.Message.Calls) == 0
		for _, call := range turn.Message.Calls {
			state.ToolCalls++
			step := Step{Call: call, Ordinal: state.ToolCalls}
			entry, found := registry[call.Name]
			switch {
			case !found:
				step.Invalid = "当前没有这个工具。"
			case !isJSONObject(call.Arguments):
				step.Invalid = "工具参数必须是有效的 JSON 对象。"
			case entry.propose != nil:
				proposal, err := entry.propose(call.Arguments)
				if err != nil {
					step.Invalid = "写工具参数无效，请核对必填字段和值。"
				} else {
					step.Proposal = proposal
				}
			}
			state.Steps = append(state.Steps, step)
		}
		if journal.Save != nil {
			if err := journal.Save(ctx, state); err != nil {
				return nil, err
			}
		}
	}
}

func (runner *Native) execute(ctx context.Context, state *State, step Step, tool runtimeTool, journal Journal) error {
	progress, _ := ctx.Value(progressKey{}).(func(ToolProgress) error)
	if progress != nil {
		if err := progress(ToolProgress{Kind: "tool_started", Tool: step.Call.Name, CallID: step.Call.ID}); err != nil {
			return err
		}
	}
	start := time.Now()
	result := ToolResult{Outcome: "ok"}
	if step.Invalid != "" {
		result.Content, result.Outcome = step.Invalid, "invalid"
	} else if step.Proposal == nil {
		if tool.read == nil {
			result.Content, result.Outcome = "工具已不可用。", "unavailable"
		} else {
			content, err := tool.read(ctx, step.Call.Arguments)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				result.Content, result.Outcome = "工具执行失败，请核对参数或依据其他信息回答。", "failed"
			} else {
				result.Content = content
			}
		}
	}
	advance := func(txCtx context.Context) (ToolResult, error) {
		if step.Proposal != nil {
			switch step.Decision {
			case "reject":
				result.Content, result.Outcome = "用户拒绝了这项操作；没有执行。", "rejected"
			case "approve":
				if tool.write == nil || step.Proposal.Version != 1 {
					return ToolResult{}, errors.New("approved tool definition is unavailable")
				}
				content, err := tool.write(txCtx, step.Proposal.Arguments, step.ApprovalID)
				if err != nil {
					if !isTodoBusinessError(err) {
						return ToolResult{}, fmt.Errorf("apply approved tool: %w", err)
					}
					result.Content, result.Outcome = "这项操作未完成，待办不存在或参数已不适用。", "failed"
				} else {
					result.Content = content
				}
			default:
				return ToolResult{}, errors.New("approved tool has no decision")
			}
		}
		result.LatencyMS = time.Since(start).Milliseconds()
		state.Messages = append(state.Messages, ModelMessage{Role: "tool", ToolCallID: step.Call.ID, Content: result.Content})
		state.Cursor++
		state.Hits = runner.registry.All()
		state.LastCitation = runner.registry.last
		if runner.audits != nil {
			state.SQLAudits = runner.audits.all()
		}
		return result, nil
	}
	if journal.Commit != nil {
		if err := journal.Commit(ctx, state, step, advance); err != nil {
			return err
		}
	} else if step.Proposal != nil {
		return errors.New("approved tool requires a journal transaction")
	} else if _, err := advance(ctx); err != nil {
		return err
	}
	if progress != nil {
		return progress(ToolProgress{Kind: "tool_ended", Tool: step.Call.Name, CallID: step.Call.ID})
	}
	return nil
}

func isJSONObject(raw string) bool {
	var object map[string]json.RawMessage
	return len(raw) <= 64*1024 && json.Unmarshal([]byte(raw), &object) == nil && object != nil
}

func estimateMessages(messages []ModelMessage, tools []ModelTool) int64 {
	serialized, _ := json.Marshal(messages)
	total := len(serialized)
	for _, tool := range tools {
		total += len(tool.Name) + len(tool.Description) + len(tool.Parameters)
	}
	return int64(total+2) / 3
}
