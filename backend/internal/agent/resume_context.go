package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/luo303/mindos/backend/internal/chatmodel"
)

func modelIdentity(target *chatmodel.Resolved) string {
	// 密钥允许轮换；更换端点或模型不能带走旧快照的上下文。
	sum := sha256.Sum256([]byte(strings.TrimRight(target.BaseURL, "/") + "\x00" + target.Model))
	return hex.EncodeToString(sum[:])
}

func (runner *Native) refreshContext(ctx context.Context, state *State) error {
	if runner.modelIdentity != state.ModelIdentity {
		return &chatmodel.CallError{Code: "approval_model_changed", Message: "原对话模型配置已改变，未执行剩余操作。请重新发起对话。"}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var chunkIDs, memoryIDs []int64
	for _, hit := range state.Hits {
		chunkIDs = append(chunkIDs, hit.ChunkID)
		state.LastCitation = max(state.LastCitation, hit.N)
	}
	callNames := make(map[string]string)
	for _, message := range state.Messages {
		if message.Role == "assistant" {
			clear(callNames)
		}
		for _, call := range message.Calls {
			callNames[call.ID] = call.Name
		}
		if message.Role == "tool" && callNames[message.ToolCallID] == "search_memory" {
			var hits []MemoryHit
			if json.Unmarshal([]byte(message.Content), &hits) == nil {
				for _, hit := range hits {
					memoryIDs = append(memoryIDs, hit.ID)
				}
			}
		}
	}
	// 查不到权限时不复用旧证据；保留工具消息占位，协议中的调用/结果配对不变。
	var visibleChunks []int64
	if runner.visibleChunks != nil && len(chunkIDs) > 0 {
		visibleChunks, _ = runner.visibleChunks(ctx, chunkIDs)
	}
	var versions map[int64]int
	if runner.visibleMemories != nil && len(memoryIDs) > 0 {
		versions, _ = runner.visibleMemories(ctx, memoryIDs)
	}
	chunks := make(map[int64]bool, len(visibleChunks))
	for _, id := range visibleChunks {
		chunks[id] = true
	}
	validNumbers := make(map[int]bool)
	visibleHits := state.Hits[:0]
	for _, hit := range state.Hits {
		if chunks[hit.ChunkID] {
			visibleHits = append(visibleHits, hit)
			validNumbers[hit.N] = true
		}
	}
	state.Hits = visibleHits
	runner.registry.restore(visibleHits, state.LastCitation)
	state.Messages[0].Content = runner.instruction
	messages := state.Messages[:0]
	externalAllowed := make(map[string]bool, len(runner.externalTools))
	for _, tool := range runner.externalTools {
		externalAllowed[tool.Target.ModelName()] = true
	}
	clear(callNames)
	for _, message := range state.Messages {
		if message.Role == "assistant" {
			clear(callNames)
			for index, call := range message.Calls {
				callNames[call.ID] = call.Name
				if strings.HasPrefix(call.Name, "mcp_") && !externalAllowed[call.Name] {
					message.Calls[index].Arguments = "{}"
				}
			}
		}
		if message.MemoryDefaults {
			// 默认记忆没有逐项版本标记，不从旧快照重用。
			continue
		}
		if message.Role == "tool" {
			if name := callNames[message.ToolCallID]; strings.HasPrefix(name, "mcp_") && !externalAllowed[name] {
				if message.ExternalOutcome == "unknown" {
					message.Content = "外部操作结果未知，请到目标系统核对，不要直接重试。"
				} else {
					message.Content = "暂停前的外部工具结果已不可用。"
				}
			}
			switch callNames[message.ToolCallID] {
			case "search_memory":
				message.Content = filterSavedResults(message.Content, func(hit MemoryHit) bool {
					return hit.Version > 0 && versions[hit.ID] == hit.Version
				})
			case "search_knowledge":
				message.Content = filterSavedResults(message.Content, func(hit searchOutput) bool { return validNumbers[hit.N] })
			case "query_knowledge":
				// 任意聚合结果没有可复查的来源编号，不能宣称仍可见。
				message.Content = "暂停前的统计结果未重新验证；如仍需要，请重新查询。"
			}
		}
		messages = append(messages, message)
	}
	state.Messages = messages
	return nil
}

func filterSavedResults[T any](content string, keep func(T) bool) string {
	var items []T
	if err := json.Unmarshal([]byte(content), &items); err == nil {
		filtered := make([]T, 0, len(items))
		for _, item := range items {
			if keep(item) {
				filtered = append(filtered, item)
			}
		}
		if len(filtered) > 0 || len(items) == 0 {
			if encoded, err := json.Marshal(filtered); err == nil {
				return string(encoded)
			}
		}
	}
	return "暂停前的结果已不可用。"
}
