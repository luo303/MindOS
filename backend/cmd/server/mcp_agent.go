package main

import (
	"context"
	"encoding/json"
	"errors"

	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/chat"
	"github.com/luo303/mindos/backend/internal/mcp"
)

type mcpAgent struct{ service *mcp.Service }

func (adapter mcpAgent) Load(ctx context.Context, owner int64, ids []int64) ([]agent.ExternalTool, error) {
	var bindings []mcp.ToolBinding
	var err error
	if ids == nil {
		bindings, err = adapter.service.LoadEnabledTools(ctx, owner)
		if errors.Is(err, mcp.ErrDisabled) {
			return nil, nil
		}
	} else {
		bindings, err = adapter.service.LoadTools(ctx, owner, ids)
	}
	switch {
	case errors.Is(err, mcp.ErrDisabled), errors.Is(err, mcp.ErrOAuthDisabled), errors.Is(err, mcp.ErrInvalid), errors.Is(err, mcp.ErrNotFound):
		return nil, chat.ErrExternalUnavailable
	case err != nil:
		return nil, err
	}
	tools := make([]agent.ExternalTool, 0, len(bindings))
	for _, binding := range bindings {
		tools = append(tools, agent.ExternalTool{
			Target: agent.ExternalTarget{
				ConnectionID: binding.ConnectionID, ConnectionVersion: binding.ConnectionVersion, ToolID: binding.ToolID,
				ToolVersion: binding.ToolVersion, Fingerprint: binding.Fingerprint, Name: binding.Name,
				ConnectionName: binding.ConnectionName, Endpoint: binding.Endpoint, Policy: string(binding.Policy),
			},
			Description: binding.Description, Schema: binding.Schema, Policy: string(binding.Policy),
		})
	}
	return tools, nil
}

func (adapter mcpAgent) Validate(ctx context.Context, owner int64, tool agent.ExternalTool) error {
	return adapter.service.ValidateBinding(ctx, owner, mcpBinding(tool.Target))
}

func (adapter mcpAgent) ValidateWrite(ctx context.Context, tx *gorm.DB, owner int64, target agent.ExternalTarget) error {
	return adapter.service.ValidateBindingTx(ctx, tx, owner, mcpBinding(target))
}

func (adapter mcpAgent) prepare(ctx context.Context, owner int64, target agent.ExternalTarget, args json.RawMessage) (agent.ExternalCall, func(), error) {
	prepared, err := adapter.service.Prepare(ctx, owner, mcpBinding(target), args)
	if err != nil {
		return nil, nil, err
	}
	invoke := func(ctx context.Context) agent.ToolResult {
		result, ok := prepared.Invoke(ctx)
		if !ok {
			return agent.ToolResult{Outcome: "unknown", Content: "外部操作结果未知，请到目标系统核对，不要直接重试。"}
		}
		return agent.ToolResult{Outcome: "ok", Content: result}
	}
	return invoke, prepared.Close, nil
}

func mcpBinding(target agent.ExternalTarget) mcp.ToolBinding {
	return mcp.ToolBinding{
		ConnectionID: target.ConnectionID, ConnectionVersion: target.ConnectionVersion, ToolID: target.ToolID,
		ToolVersion: target.ToolVersion, Fingerprint: target.Fingerprint, Name: target.Name,
		ConnectionName: target.ConnectionName, Endpoint: target.Endpoint, Policy: mcp.Policy(target.Policy),
	}
}

func withMCPAgent(builder *agent.Builder, service *chat.Service, connections *mcp.Service) {
	adapter := mcpAgent{service: connections}
	builder.WithExternalTools(adapter.prepare).WithExternalWriteValidation(mcp.ValidateArguments)
	service.WithExternalTools(adapter)
}
