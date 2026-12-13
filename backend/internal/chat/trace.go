package chat

import (
	"encoding/json"

	"github.com/luo303/mindos/backend/internal/agent"
)

// traceFromState 把 Agent 运行状态转成收尾快照。没有过程项时返回 nil，
// 普通直答不会出现空的思考区块。
func traceFromState(state *agent.State) *TracePayload {
	if state == nil || len(state.Trace) == 0 {
		return nil
	}
	items := make([]agent.TraceItem, len(state.Trace))
	copy(items, state.Trace)
	return &TracePayload{
		Rounds:    state.Iterations,
		ToolCalls: state.ToolCalls,
		ElapsedMS: state.ElapsedMS,
		Items:     items,
	}
}

// traceJSON 生成 messages.trace 的列值；序列化失败只放弃 trace，不影响回答。
func traceJSON(state *agent.State) NullableJSON {
	payload := traceFromState(state)
	if payload == nil {
		return nil
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	return NullableJSON(encoded)
}
