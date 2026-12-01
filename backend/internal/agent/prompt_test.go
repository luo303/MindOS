package agent

import (
	"context"
	"encoding/json"

	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/todo"
	"slices"
	"strings"
	"testing"
)

func TestLorePromptMatchesToolsSentToModel(t *testing.T) {
	conversation := RunMeta{CheckpointID: "checkpoint", ConversationID: 1}
	for _, test := range []struct {
		name      string
		meta      RunMeta
		todos     bool
		sql       bool
		memory    bool
		wantTools []string
	}{
		{name: "仅知识检索", wantTools: []string{"search_knowledge"}},
		{name: "会话开启长期记忆", meta: RunMeta{ConversationID: 1, MemoryEnabled: true}, memory: true, wantTools: []string{"search_knowledge", "search_memory"}},
		{name: "关闭长期记忆", meta: conversation, memory: true, wantTools: []string{"search_knowledge"}},
		{name: "单轮不能写", meta: RunMeta{CheckpointID: "checkpoint"}, todos: true, wantTools: []string{"search_knowledge", "list_todos"}},
		{name: "没有断点存储只读", meta: RunMeta{ConversationID: 1}, todos: true, wantTools: []string{"search_knowledge", "list_todos"}},
		{name: "会话可审批和统计", meta: conversation, todos: true, sql: true,
			wantTools: []string{"search_knowledge", "query_knowledge", "list_todos", "create_todo", "update_todo", "delete_todo"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var todos *todo.Service
			if test.todos {
				todos = todo.NewService(nil)
			}
			var sqlRunner SQLRunner
			if test.sql {
				sqlRunner = NewSQLExecutor(nil)
			}
			builder := NewBuilder(&fakeRetriever{}, sqlRunner, todos, DefaultLimits(), 5)
			if test.memory {
				builder.WithMemorySearch(&memoryToolStub{})
			}
			runner := builder.Build(&chatmodel.Resolved{}, test.meta, NewRegistry(), "你是谁？", nil).(*Native)
			var prompt string
			var definitions []ModelTool
			runner.stream = func(_ context.Context, messages []ModelMessage, tools []ModelTool, _ int, _ func(string) error) (ModelTurn, error) {
				prompt, definitions = messages[0].Content, tools
				return ModelTurn{Message: ModelMessage{Role: "assistant", Content: "你好，我是 Lore。"}}, nil
			}
			if _, _, err := runner.Run(t.Context(), []HistoryMessage{{Role: "user", Content: "你是谁？"}}, Journal{}, nil); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(prompt, "你是 Lore，MindOS 的个人知识与行动助手") {
				t.Errorf("主提示词未传入：%q", prompt)
			}
			wantReadOnly := !slices.Contains(test.wantTools, "create_todo")
			if gotReadOnly := strings.Contains(prompt, "当前没有可用的待办写工具"); gotReadOnly != wantReadOnly {
				t.Errorf("待办写入提示与工具不匹配：readOnly=%v，应为 %v", gotReadOnly, wantReadOnly)
			}
			if len(definitions) != len(test.wantTools) {
				t.Fatalf("注册了 %d 个工具，应为 %v", len(definitions), test.wantTools)
			}
			if got := strings.Contains(prompt, "我的背景、偏好、习惯"); got != slices.Contains(test.wantTools, "search_memory") {
				t.Errorf("个性化场景的提示词与记忆工具不匹配：%v", got)
			}
			for _, name := range []string{"search_knowledge", "search_memory", "query_knowledge", "list_todos", "create_todo", "update_todo", "delete_todo"} {
				want := slices.Contains(test.wantTools, name)
				bound := slices.ContainsFunc(definitions, func(info ModelTool) bool { return info.Name == name })
				if mentioned := strings.Contains(prompt, name); bound != want || mentioned != want {
					t.Errorf("%s：已注册=%v，提示词提及=%v，应启用=%v", name, bound, mentioned, want)
				}
			}
			for _, info := range definitions {
				assertLoreToolSchema(t, info)
			}
		})
	}
}

func assertLoreToolSchema(t *testing.T, info ModelTool) {
	t.Helper()
	var required []string
	switch info.Name {
	case "search_knowledge":
		required = []string{"query"}
	case "query_knowledge":
		required = []string{"sql"}
	case "create_todo":
		required = []string{"title"}
	case "update_todo":
		required = []string{"id"}
	case "delete_todo":
		required = []string{"ids"}
	}
	var params struct {
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(info.Parameters, &params); err != nil {
		t.Fatalf("%s schema: %v", info.Name, err)
	}
	if !slices.Equal(params.Required, required) {
		t.Errorf("%s 必填项为 %v，应为 %v", info.Name, params.Required, required)
	}
}
