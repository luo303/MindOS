package agent

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Native 执行一个有界模型循环；每次问答或恢复使用独立实例。
type Native struct {
	stream          func(context.Context, []ModelMessage, []ModelTool, func(ModelDelta) error) (ModelTurn, error)
	limits          Limits
	maxOutput       int64
	registry        *Registry
	audits          *auditLog
	tools           []runtimeTool
	instruction     string
	modelIdentity   string
	visibleChunks   func(context.Context, []int64) ([]int64, error)
	visibleMemories func(context.Context, []int64) (map[int64]int, error)
	externalTools   []ExternalTool
}

// Proposal 是通过静态校验、尚未执行的写请求。
type Proposal struct {
	Arguments         json.RawMessage
	Summary           string
	Version           int
	Target            *ExternalTarget `json:",omitempty"`
	ExternalArguments string          `json:",omitempty"`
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
	// Trace 是本轮思考过程时间线；随断点保存，恢复后继续追加。
	Trace         []TraceItem `json:",omitempty"`
	ElapsedMS     int64       `json:",omitempty"`
	Complete      bool
	ExternalTools []ExternalTool `json:",omitempty"`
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
	Commit   func(ctx context.Context, state *State, step Step, execute func(context.Context) (ToolResult, error)) error
	Save     func(context.Context, *State) error
	External func(context.Context, *State, Step, ExternalPreflight, func(ToolResult)) error
}

// Run 从构建好的会话上下文开始；result 为 nil 且无错误表示等待审批。
func (runner *Native) Run(ctx context.Context, history []HistoryMessage, journal Journal, emit func(string) error) (*State, *Result, error) {
	state := &State{Version: 1, ModelIdentity: runner.modelIdentity, Messages: []ModelMessage{{Role: "system", Content: runner.instruction}}}
	if len(runner.externalTools) != 0 {
		state.Version = 2
		state.ExternalTools = runner.externalTools
	}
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
	if !IsSupportedStateVersion(state.Version) || state.Cursor < 0 || state.Cursor > len(state.Steps) || state.Iterations < 1 || len(state.Messages) < 2 {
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
				CompletionTokens: state.CompletionTokens, SQLAudits: state.SQLAudits}, nil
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
		estimated := estimateMessages(state.Messages, definitions)
		if runner.limits.ContextWindow > 0 {
			inputBudget := runner.limits.ContextWindow - runner.limits.ContextMargin - max(runner.limits.OutputReserve, runner.maxOutput)
			if estimated > inputBudget {
				return nil, ErrContextWindowExceeded
			}
		}
		state.Iterations++
		if journal.Save != nil {
			// 保存尝试次数，避免反复重启绕过最大模型轮数。
			if err := journal.Save(ctx, state); err != nil {
				return nil, err
			}
		}
		turnStart := time.Now()
		var reasoning reasoningPreview
		turn, err := runner.stream(ctx, state.Messages, definitions, func(delta ModelDelta) error {
			if err := reasoning.report(ctx, state, delta.Reasoning); err != nil {
				return err
			}
			if delta.Content != "" && emit != nil {
				return emit(delta.Content)
			}
			return nil
		})
		state.ElapsedMS += time.Since(turnStart).Milliseconds()
		if err != nil {
			// 失败时只保留已经成功下发的过程，不再尝试发送收尾事件。
			state.addThinking(TraceSourceReasoning, reasoning.text.String())
			return nil, err
		}
		usage := turn.Usage
		if usage == nil {
			usage = &ModelUsage{PromptTokens: estimated, CompletionTokens: estimateMessages([]ModelMessage{turn.Message}, nil)}
		}
		state.PromptTokens += usage.PromptTokens
		state.CompletionTokens += usage.CompletionTokens
		state.Messages = append(state.Messages, turn.Message)
		// 工具调用前的正文与 reasoning 都是过程说明，不进最终回答。
		if err := state.recordThinking(ctx, TraceSourceReasoning, turn.Reasoning); err != nil {
			return nil, err
		}
		if len(turn.Message.Calls) > 0 {
			if err := state.recordThinking(ctx, TraceSourceContent, turn.Message.Content); err != nil {
				return nil, err
			}
		} else {
			state.Answer += turn.Message.Content
		}
		if len(turn.Message.Calls) > runner.limits.MaxToolCalls-state.ToolCalls {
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

func estimateMessages(messages []ModelMessage, tools []ModelTool) int64 {
	serialized, _ := json.Marshal(messages)
	total := len(serialized)
	for _, tool := range tools {
		total += len(tool.Name) + len(tool.Description) + len(tool.Parameters)
	}
	return int64(total+2) / 3
}
