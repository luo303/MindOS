package agent

import (
	"encoding/json"
	"fmt"
	"strings"
)

// previewArguments 生成给界面展示的参数预览：先递归脱敏，再按上限截断。
// 工具实际收到的参数不受影响。
func previewArguments(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return truncateTraceText(raw, maxToolTextChars)
	}
	redactSensitive(value)
	encoded, err := json.Marshal(value)
	if err != nil {
		return truncateTraceText(raw, maxToolTextChars)
	}
	return truncateTraceText(string(encoded), maxToolTextChars)
}

func redactSensitive(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			if sensitiveKey(key) {
				typed[key] = "[redacted]"
				continue
			}
			redactSensitive(item)
		}
	case []any:
		for _, item := range typed {
			redactSensitive(item)
		}
	}
}

var sensitiveKeyNormalizer = strings.NewReplacer("_", "", "-", "", " ", "")

func sensitiveKey(key string) bool {
	normalized := strings.ToLower(sensitiveKeyNormalizer.Replace(key))
	switch normalized {
	case "authorization", "proxyauthorization", "token", "accesstoken", "refreshtoken", "idtoken",
		"secret", "clientsecret", "apikey", "password", "credential", "credentials", "cookie":
		return true
	}
	return strings.Contains(normalized, "password") || strings.Contains(normalized, "secret") ||
		strings.Contains(normalized, "credential") || strings.Contains(normalized, "apikey") ||
		strings.HasSuffix(normalized, "token")
}

func outcomeSuffix(outcome string) string {
	switch outcome {
	case "rejected":
		return "已拒绝"
	case "failed":
		return "执行失败"
	case "invalid":
		return "参数无效"
	case "unavailable":
		return "工具不可用"
	default:
		return ""
	}
}

func withOutcome(base, outcome string) string {
	if suffix := outcomeSuffix(outcome); suffix != "" {
		return base + " · " + suffix
	}
	return base
}

func summarizeSearchKnowledge(arguments string, result ToolResult) (string, string) {
	var input searchInput
	_ = json.Unmarshal([]byte(arguments), &input)
	prefix := ""
	if input.Query != "" {
		prefix = "「" + input.Query + "」"
	}
	base := prefix + "搜索知识库"
	if result.Outcome != "ok" {
		return withOutcome(base, result.Outcome), ""
	}
	var hits []searchOutput
	if err := json.Unmarshal([]byte(result.Content), &hits); err != nil {
		return base + "：完成", truncateTraceText(result.Content, 200)
	}
	if len(hits) == 0 {
		return prefix + "未找到匹配片段", ""
	}
	titles := make(map[string]struct{}, len(hits))
	for _, hit := range hits {
		titles[hit.Title] = struct{}{}
	}
	return fmt.Sprintf("%s找到 %d 个匹配片段，来自 %d 个文档", prefix, len(hits), len(titles)), ""
}

func summarizeQueryKnowledge(_ string, result ToolResult) (string, string) {
	base := "执行只读查询"
	if result.Outcome != "ok" {
		return withOutcome(base, result.Outcome), ""
	}
	var output sqlOutput
	if err := json.Unmarshal([]byte(result.Content), &output); err != nil {
		return "查询完成", truncateTraceText(result.Content, 200)
	}
	summary := fmt.Sprintf("查询返回 %d 行", output.RowCount)
	if output.Truncated {
		summary += "（已截断）"
	}
	return summary, ""
}

func summarizeSearchMemory(arguments string, result ToolResult) (string, string) {
	var input memorySearchInput
	_ = json.Unmarshal([]byte(arguments), &input)
	prefix := ""
	if input.Query != "" {
		prefix = "「" + input.Query + "」"
	}
	base := prefix + "检索记忆"
	if result.Outcome != "ok" {
		return withOutcome(base, result.Outcome), ""
	}
	var hits []MemoryHit
	if err := json.Unmarshal([]byte(result.Content), &hits); err != nil {
		return base + "：完成", truncateTraceText(result.Content, 200)
	}
	if len(hits) == 0 {
		return prefix + "未找到相关记忆", ""
	}
	return fmt.Sprintf("%s找到 %d 条相关记忆", prefix, len(hits)), ""
}

func summarizeListTodos(arguments string, result ToolResult) (string, string) {
	base := "查看待办"
	if result.Outcome != "ok" {
		return withOutcome(base, result.Outcome), ""
	}
	var items []todoOutput
	if err := json.Unmarshal([]byte(result.Content), &items); err != nil {
		return base + "：完成", truncateTraceText(result.Content, 200)
	}
	if len(items) == 0 {
		return "没有符合条件的待办", ""
	}
	return fmt.Sprintf("列出 %d 条待办", len(items)), ""
}

func summarizeCreateTodo(arguments string, result ToolResult) (string, string) {
	var input createTodoInput
	base := "创建待办"
	if json.Unmarshal([]byte(arguments), &input) == nil && input.Title != "" {
		base += "：" + input.Title
	}
	return withOutcome(base, result.Outcome), ""
}

func summarizeUpdateTodo(arguments string, result ToolResult) (string, string) {
	var input updateTodoInput
	base := "修改待办"
	if json.Unmarshal([]byte(arguments), &input) == nil && input.ID > 0 {
		base = fmt.Sprintf("修改待办 #%d", input.ID)
	}
	return withOutcome(base, result.Outcome), ""
}

func summarizeDeleteTodo(arguments string, result ToolResult) (string, string) {
	var input deleteTodoInput
	base := "删除待办"
	if json.Unmarshal([]byte(arguments), &input) == nil {
		ids := append([]int64(nil), input.IDs...)
		if len(ids) == 0 && input.ID > 0 {
			ids = append(ids, input.ID)
		}
		if len(ids) > 0 {
			base = deleteSummary(ids)
		}
	}
	return withOutcome(base, result.Outcome), ""
}

// summarizeExternal 只展示连接名、工具名与成败，不回显外部结果正文。
func summarizeExternal(target ExternalTarget) toolSummaryFunc {
	return func(_ string, result ToolResult) (string, string) {
		status := "调用完成"
		switch result.Outcome {
		case "ok":
			status = "调用完成"
		case "rejected":
			status = "已拒绝"
		case "failed":
			status = "调用失败"
		case "invalid", "unavailable", "not_executed":
			status = "未执行"
		case "unknown":
			status = "结果未知，请到目标系统核对"
		default:
			status = result.Outcome
		}
		return fmt.Sprintf("%s / %s · %s", target.ConnectionName, target.Name, status), ""
	}
}
