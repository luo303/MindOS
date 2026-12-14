package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/luo303/mindos/backend/internal/todo"
)

type listTodosInput struct {
	Status string `json:"status,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type todoOutput struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Status      string `json:"status"`
	Priority    int    `json:"priority"`
	DueAt       string `json:"due_at,omitempty"`
	Source      string `json:"source"`
}

func listTodos(ctx context.Context, in listTodosInput, svc *todo.Service, ownerID int64) ([]todoOutput, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 20 {
		limit = 20
	}
	items, err := svc.List(ctx, ownerID, todo.Filter{Status: in.Status, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]todoOutput, 0, len(items))
	for _, t := range items {
		item := todoOutput{
			ID: t.ID, Title: t.Title, Description: t.Description,
			Status: t.Status, Priority: t.Priority, Source: t.Source,
		}
		if t.DueAt != nil {
			item.DueAt = t.DueAt.Format(time.RFC3339)
		}
		out = append(out, item)
	}
	return out, nil
}

type createTodoInput struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Priority    int    `json:"priority,omitempty"`
	DueAt       string `json:"due_at,omitempty"`
}

type updateTodoInput struct {
	ID          int64  `json:"id"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	Status      string `json:"status,omitempty"`
	Priority    int    `json:"priority,omitempty"`
}

type deleteTodoInput struct {
	IDs []int64 `json:"ids"`
	// ID 保留给模型/历史调用只传单条的情况。
	ID int64 `json:"id,omitempty"`
}

func deleteSummary(ids []int64) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, "#"+fmt.Sprint(id))
	}
	summary := "删除待办 " + strings.Join(parts, "、")
	if len([]rune(summary)) > 160 {
		return "删除 " + fmt.Sprint(len(ids)) + " 条待办"
	}
	return summary
}

func todoWriteTools(service *todo.Service, owner int64) []runtimeTool {
	const textFields = `"title":{"type":"string","maxLength":200},"description":{"type":"string","maxLength":5000},"priority":{"type":"integer","enum":[1,2,3]}`
	return []runtimeTool{
		withSummary(writeTool("create_todo", "提交新增一条待办的审批；只要计划或草稿时不用此工具。截止时间必须明确且带时区。",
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
			}), summarizeCreateTodo),
		withSummary(writeTool("update_todo", "提交一条待办的修改审批。仅传要改的字段；标记完成用 status=done。",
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
			}), summarizeUpdateTodo),
		withSummary(writeTool("delete_todo", "提交删除一条或多条待办的审批。参数用 ids 数组；完成或取消应改状态，不删除。",
			`{"ids":{"type":"array","items":{"type":"integer","minimum":1},"maxItems":100}}`, []string{"ids"}, validateDeleteTodo,
			func(ctx context.Context, input deleteTodoInput, _ int64) (string, error) {
				deleted, err := service.DeleteMany(ctx, owner, input.IDs)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("已删除 %d 条待办。", deleted), nil
			}), summarizeDeleteTodo),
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

func validateDeleteTodo(input *deleteTodoInput) (string, error) {
	ids := make([]int64, 0, len(input.IDs)+1)
	seen := make(map[int64]struct{}, len(input.IDs))
	for _, id := range input.IDs {
		if id <= 0 {
			return "", todo.ErrNoIDs
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 && input.ID > 0 {
		ids = append(ids, input.ID)
	}
	if len(ids) == 0 || len(ids) > 100 {
		return "", todo.ErrNoIDs
	}
	input.IDs, input.ID = ids, 0
	return deleteSummary(ids), nil
}

func isTodoBusinessError(err error) bool {
	return errors.Is(err, todo.ErrNotFound) || errors.Is(err, todo.ErrInvalidStatus) || errors.Is(err, todo.ErrInvalidPriority) ||
		errors.Is(err, todo.ErrInvalidTitle) || errors.Is(err, todo.ErrTitleTooLong) || errors.Is(err, todo.ErrDescriptionTooLong) ||
		errors.Is(err, todo.ErrNoIDs) || errors.Is(err, todo.ErrTooManyIDs)
}
