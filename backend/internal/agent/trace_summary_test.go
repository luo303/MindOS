package agent

import (
	"strings"
	"testing"
)

func TestPreviewArgumentsRedactsSensitiveKeys(t *testing.T) {
	preview := previewArguments(`{"query":"ok","authorization":"Bearer x","nested":{"access_token":"t","token_count":3},"items":[{"client_secret":"s"}]}`)
	for _, leaked := range []string{"Bearer x", `"t"`, `"s"`} {
		if strings.Contains(preview, leaked) {
			t.Fatalf("preview leaked %q: %s", leaked, preview)
		}
	}
	if !strings.Contains(preview, `"token_count":3`) || !strings.Contains(preview, `"query":"ok"`) {
		t.Fatalf("non-sensitive values changed: %s", preview)
	}
	if strings.Count(preview, "[redacted]") != 3 {
		t.Fatalf("redaction count wrong: %s", preview)
	}

	long := previewArguments(`{"query":"` + strings.Repeat("x", maxToolTextChars+20) + `"}`)
	if len([]rune(long)) > maxToolTextChars {
		t.Fatalf("preview runes = %d", len([]rune(long)))
	}
}

func TestToolSummariesDescribeStructuredResults(t *testing.T) {
	cases := []struct {
		name      string
		summarize toolSummaryFunc
		arguments string
		result    ToolResult
		want      string
	}{
		{name: "search hits", summarize: summarizeSearchKnowledge,
			arguments: `{"query":"人形机器人"}`,
			result:    ToolResult{Outcome: "ok", Content: `[{"n":1,"title":"报告"},{"n":2,"title":"报告"},{"n":3,"title":"新闻"}]`},
			want:      "「人形机器人」找到 3 个匹配片段，来自 2 个文档"},
		{name: "search empty", summarize: summarizeSearchKnowledge,
			arguments: `{"query":"火星"}`,
			result:    ToolResult{Outcome: "ok", Content: `[]`},
			want:      "「火星」未找到匹配片段"},
		{name: "search failed", summarize: summarizeSearchKnowledge,
			arguments: `{"query":"火星"}`,
			result:    ToolResult{Outcome: "failed", Content: "工具执行失败"},
			want:      "「火星」搜索知识库 · 执行失败"},
		{name: "sql rows", summarize: summarizeQueryKnowledge,
			result: ToolResult{Outcome: "ok", Content: `{"columns":["count"],"rows":[["3"]],"row_count":3,"truncated":true}`},
			want:   "查询返回 3 行（已截断）"},
		{name: "memory hits", summarize: summarizeSearchMemory,
			arguments: `{"query":"项目进度"}`,
			result:    ToolResult{Outcome: "ok", Content: `[{"id":1,"text":"a"},{"id":2,"text":"b"}]`},
			want:      "「项目进度」找到 2 条相关记忆"},
		{name: "todos", summarize: summarizeListTodos,
			result: ToolResult{Outcome: "ok", Content: `[{"id":1},{"id":2}]`},
			want:   "列出 2 条待办"},
		{name: "create rejected", summarize: summarizeCreateTodo,
			arguments: `{"title":"写周报"}`,
			result:    ToolResult{Outcome: "rejected"},
			want:      "创建待办：写周报 · 已拒绝"},
		{name: "update", summarize: summarizeUpdateTodo,
			arguments: `{"id":7,"status":"done"}`,
			result:    ToolResult{Outcome: "ok"},
			want:      "修改待办 #7"},
		{name: "delete", summarize: summarizeDeleteTodo,
			arguments: `{"ids":[3,4]}`,
			result:    ToolResult{Outcome: "ok"},
			want:      "删除待办 #3、#4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			summary, _ := tc.summarize(tc.arguments, tc.result)
			if summary != tc.want {
				t.Fatalf("summary = %q, want %q", summary, tc.want)
			}
		})
	}
}

func TestExternalSummaryUsesNamesAndOutcome(t *testing.T) {
	target := ExternalTarget{ConnectionName: "团队仓库", Name: "create_issue"}
	summary, detail := summarizeExternal(target)(`{"title":"x"}`, ToolResult{Outcome: "ok", Content: "secret body"})
	if summary != "团队仓库 / create_issue · 调用完成" || detail != "" {
		t.Fatalf("summary = %q, detail = %q", summary, detail)
	}
	summary, _ = summarizeExternal(target)("", ToolResult{Outcome: "unknown"})
	if summary != "团队仓库 / create_issue · 结果未知，请到目标系统核对" {
		t.Fatalf("unknown summary = %q", summary)
	}
}
