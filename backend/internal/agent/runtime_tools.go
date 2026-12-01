package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/todo"
)

// Build 装配本次运行允许使用的工具。恢复时会重新应用当前账号策略。
func (builder *Builder) Build(target *chatmodel.Resolved, meta RunMeta, registry *Registry, question string, onHits func([]Numbered)) Runner {
	client := newModelClient(FromResolved(target, 0))
	runner := &Native{stream: client.stream, registry: registry, audits: &auditLog{}, limits: builder.limits}
	runner.modelIdentity = modelIdentity(target)
	if builder.visibleChunks != nil {
		runner.visibleChunks = func(ctx context.Context, ids []int64) ([]int64, error) {
			return builder.visibleChunks(ctx, meta.OwnerID, ids)
		}
	}
	canWrite := builder.todos != nil && meta.ConversationID > 0 && meta.CheckpointID != ""
	runner.instruction = lorePrompt(builder.sqlRunner != nil, builder.todos != nil, canWrite)
	if builder.retriever != nil {
		runner.tools = append(runner.tools, readTool("search_knowledge", "查文档或笔记正文，返回片段和引用编号 n；空数组仅表示本次未命中。",
			`{"query":{"type":"string","description":"用原文可能出现的实体名、主题词或标题"},"limit":{"type":"integer","description":"默认 5，最多 10"}}`, []string{"query"},
			func(ctx context.Context, input searchInput) ([]searchOutput, error) {
				return searchKnowledge(ctx, input, builder.retriever, meta.OwnerID, registry, builder.maxResults, onHits)
			}))
	}
	if builder.sqlRunner != nil {
		runner.tools = append(runner.tools, readTool("query_knowledge", sqlToolDescription,
			`{"sql":{"type":"string","description":"单条只读查询，显式选择允许的列"}}`, []string{"sql"},
			func(ctx context.Context, input sqlInput) (sqlOutput, error) {
				return queryKnowledge(ctx, input, builder.sqlRunner, meta.OwnerID, runner.audits)
			}))
	}
	if builder.memory != nil && meta.MemoryEnabled && meta.ConversationID > 0 {
		runner.visibleMemories = func(ctx context.Context, ids []int64) (map[int64]int, error) {
			return builder.memory.VisibleMemoryVersions(ctx, meta.OwnerID, ids)
		}
		runner.instruction += memoryToolInstruction
		runner.tools = append(runner.tools, readTool("search_memory", "按需查当前用户确认或自动保存的跨会话记忆，不查原始聊天记录。",
			`{"query":{"type":"string","description":"默认检索当前用户问题，仅在需要时补充简短关键词"},"limit":{"type":"integer","description":"默认 6，最多 10"}}`, nil,
			func(ctx context.Context, input memorySearchInput) ([]MemoryHit, error) {
				return searchMemories(ctx, input, builder.memory, meta.OwnerID, meta.ConversationID, question)
			}))
	}
	if builder.todos != nil {
		runner.tools = append(runner.tools, readTool("list_todos", "查看当前用户的待办，返回 ID 和进度。有限列表不代表全量。",
			`{"status":{"type":"string","enum":["open","in_progress","done","cancelled"]},"limit":{"type":"integer","description":"默认 10，最多 20"}}`, nil,
			func(ctx context.Context, input listTodosInput) ([]todoOutput, error) {
				return listTodos(ctx, input, builder.todos, meta.OwnerID)
			}))
	}
	if canWrite {
		runner.tools = append(runner.tools, todoWriteTools(builder.todos, meta.OwnerID)...)
	}
	return runner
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

func todoWriteTools(service *todo.Service, owner int64) []runtimeTool {
	const textFields = `"title":{"type":"string","maxLength":200},"description":{"type":"string","maxLength":5000},"priority":{"type":"integer","enum":[1,2,3]}`
	return []runtimeTool{
		writeTool("create_todo", "提交新增一条待办的审批；只要计划或草稿时不用此工具。截止时间必须明确且带时区。",
			`{`+textFields+`,"due_at":{"type":"string","format":"date-time"}}`, []string{"title"}, validateCreateTodo,
			func(ctx context.Context, input createTodoInput, approvalID int64) (string, error) {
				var dueAt *time.Time
				if input.DueAt != "" {
					due, _ := time.Parse(time.RFC3339, input.DueAt)
					dueAt = &due
				}
				item, err := service.Create(ctx, owner, todo.CreateInput{Title: input.Title, Description: input.Description,
					Priority: input.Priority, DueAt: dueAt, Source: todo.SourceAI, ApprovalID: &approvalID,
					SourceRef: todo.JSON{"approval_id": approvalID, "tool": "create_todo"}})
				if err != nil {
					return "", err
				}
				return "已创建待办：" + item.Title, nil
			}),
		writeTool("update_todo", "提交一条待办的修改审批。仅传要改的字段；标记完成用 status=done。",
			`{"id":{"type":"integer","minimum":1},`+textFields+`,"status":{"type":"string","enum":["open","in_progress","done","cancelled"]}}`, []string{"id"}, validateUpdateTodo,
			func(ctx context.Context, input updateTodoInput, _ int64) (string, error) {
				update := todo.UpdateInput{}
				if input.Title != "" {
					update.Title = &input.Title
				}
				if input.Description != "" {
					update.Description = &input.Description
				}
				if input.Status != "" {
					update.Status = &input.Status
				}
				if input.Priority != 0 {
					update.Priority = &input.Priority
				}
				item, err := service.Update(ctx, owner, input.ID, update)
				if err != nil {
					return "", err
				}
				return "已修改待办：" + item.Title, nil
			}),
		writeTool("delete_todo", "提交删除一条或多条待办的审批。参数用 ids 数组；完成或取消应改状态，不删除。",
			`{"ids":{"type":"array","items":{"type":"integer","minimum":1},"maxItems":100}}`, []string{"ids"},
			func(input *deleteTodoInput) (string, error) {
				for _, id := range input.IDs {
					if id <= 0 {
						return "", todo.ErrNoIDs
					}
				}
				input.IDs = normalizeTodoIDs(input.IDs, input.ID)
				input.ID = 0
				if len(input.IDs) == 0 || len(input.IDs) > 100 {
					return "", todo.ErrNoIDs
				}
				return deleteSummary(input.IDs), nil
			},
			func(ctx context.Context, input deleteTodoInput, _ int64) (string, error) {
				deleted, err := service.DeleteMany(ctx, owner, input.IDs)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("已删除 %d 条待办。", deleted), nil
			}),
	}
}

func validateCreateTodo(input *createTodoInput) (string, error) {
	input.Title, input.Description = strings.TrimSpace(input.Title), strings.TrimSpace(input.Description)
	if input.Title == "" || utf8.RuneCountInString(input.Title) > 200 || utf8.RuneCountInString(input.Description) > 5000 || input.Priority < 0 || input.Priority > 3 {
		return "", errors.New("invalid create todo arguments")
	}
	if input.Priority == 0 {
		input.Priority = 2
	}
	if input.DueAt != "" {
		dueAt, err := time.Parse(time.RFC3339, input.DueAt)
		if err != nil {
			return "", err
		}
		input.DueAt = dueAt.UTC().Format(time.RFC3339)
	}
	return "创建待办：" + input.Title, nil
}

func validateUpdateTodo(input *updateTodoInput) (string, error) {
	if input.ID <= 0 || utf8.RuneCountInString(input.Title) > 200 || utf8.RuneCountInString(input.Description) > 5000 || input.Priority < 0 || input.Priority > 3 ||
		(input.Title != "" && strings.TrimSpace(input.Title) == "") || (input.Title == "" && input.Description == "" && input.Status == "" && input.Priority == 0) {
		return "", errors.New("invalid update todo arguments")
	}
	switch input.Status {
	case "", todo.StatusOpen, todo.StatusInProgress, todo.StatusDone, todo.StatusCancelled:
		return fmt.Sprintf("修改待办 #%d", input.ID), nil
	default:
		return "", todo.ErrInvalidStatus
	}
}

func isTodoBusinessError(err error) bool {
	return errors.Is(err, todo.ErrNotFound) || errors.Is(err, todo.ErrInvalidStatus) || errors.Is(err, todo.ErrInvalidPriority) ||
		errors.Is(err, todo.ErrInvalidTitle) || errors.Is(err, todo.ErrTitleTooLong) || errors.Is(err, todo.ErrDescriptionTooLong) ||
		errors.Is(err, todo.ErrNoIDs) || errors.Is(err, todo.ErrTooManyIDs)
}
