package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type runtimeTool struct {
	definition      ModelTool
	read            func(context.Context, string) (string, error)
	propose         func(string) (*Proposal, error)
	write           func(context.Context, json.RawMessage, int64) (string, error)
	prepareExternal func(context.Context, json.RawMessage) (ExternalCall, func(), error)
	externalTarget  *ExternalTarget
}

func toolDefinition(name, description, props string, required []string) ModelTool {
	if required == nil {
		required = []string{}
	}
	schema, _ := json.Marshal(struct {
		Type                 string          `json:"type"`
		Properties           json.RawMessage `json:"properties"`
		Required             []string        `json:"required"`
		AdditionalProperties bool            `json:"additionalProperties"`
	}{Type: "object", Properties: json.RawMessage(props), Required: required})
	return ModelTool{Name: name, Description: description, Parameters: schema}
}

func decodeTool[T any](raw string) (T, error) {
	var input T
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&input)
	return input, err
}

func readTool[In, Out any](name, description, props string, required []string, run func(context.Context, In) (Out, error)) runtimeTool {
	return runtimeTool{definition: toolDefinition(name, description, props, required), read: func(ctx context.Context, raw string) (string, error) {
		input, err := decodeTool[In](raw)
		if err != nil {
			return "", err
		}
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		out, err := run(callCtx, input)
		if err != nil {
			return "", err
		}
		encoded, err := json.Marshal(out)
		if len(encoded) > 64*1024 {
			return "结果过多，请缩小范围后再试。", nil
		}
		return string(encoded), err
	}}
}

func writeTool[In any](name, description, props string, required []string, validate func(*In) (string, error), run func(context.Context, In, int64) (string, error)) runtimeTool {
	return runtimeTool{
		definition: toolDefinition(name, description, props, required),
		propose: func(raw string) (*Proposal, error) {
			input, err := decodeTool[In](raw)
			if err != nil {
				return nil, err
			}
			summary, err := validate(&input)
			if err != nil {
				return nil, err
			}
			args, err := json.Marshal(input)
			return &Proposal{Arguments: args, Summary: summary, Version: 1}, err
		},
		write: func(ctx context.Context, args json.RawMessage, approvalID int64) (string, error) {
			input, err := decodeTool[In](string(args))
			if err != nil {
				return "", err
			}
			if _, err := validate(&input); err != nil {
				return "", err
			}
			return run(ctx, input, approvalID)
		},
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
	if step.Proposal != nil && step.Proposal.Target != nil && step.Decision == "approve" {
		if journal.External == nil {
			return errors.New("external approval requires a receipt journal")
		}
		var prepare ExternalPreflight
		if tool.externalTarget != nil && *tool.externalTarget == *step.Proposal.Target && step.Proposal.Version == 1 {
			prepare = func(ctx context.Context) (ExternalCall, func(), error) {
				return tool.prepareExternal(ctx, step.Proposal.Arguments)
			}
		}
		if err := journal.External(ctx, state, step, prepare, func(result ToolResult) {
			runner.advanceTool(state, step, result)
		}); err != nil {
			return err
		}
		if progress != nil {
			return progress(ToolProgress{Kind: "tool_ended", Tool: step.Call.Name, CallID: step.Call.ID})
		}
		return nil
	}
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
		runner.advanceTool(state, step, result)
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

func (runner *Native) advanceTool(state *State, step Step, result ToolResult) {
	message := ModelMessage{Role: "tool", ToolCallID: step.Call.ID, Content: result.Content}
	if step.Proposal != nil && step.Proposal.Target != nil {
		message.ExternalOutcome = result.Outcome
	}
	state.Messages = append(state.Messages, message)
	state.Cursor++
	state.Hits = runner.registry.All()
	state.LastCitation = runner.registry.last
	if runner.audits != nil {
		state.SQLAudits = runner.audits.all()
	}
}

func isJSONObject(raw string) bool {
	var object map[string]json.RawMessage
	return len(raw) <= 64*1024 && json.Unmarshal([]byte(raw), &object) == nil && object != nil
}
