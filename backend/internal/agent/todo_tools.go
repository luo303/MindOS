package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/luo303/mindos/backend/internal/todo"
)

type listTodosInput struct {
	Status string `json:"status,omitempty" jsonschema:"description=可选状态：open 待处理 / in_progress 进行中 / done 已完成 / cancelled 已取消。省略则不按状态筛选"`
	Limit  int    `json:"limit,omitempty" jsonschema:"description=可选返回条数，默认 10，最多 20"`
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
	Title       string `json:"title" jsonschema:"description=待办标题，必填，不超过 200 字"`
	Description string `json:"description,omitempty" jsonschema:"description=可选说明，按用户给出的要求补充背景或验收条件"`
	Priority    int    `json:"priority,omitempty" jsonschema:"description=可选优先级 1 高 / 2 中 / 3 低，省略则默认 2"`
	DueAt       string `json:"due_at,omitempty" jsonschema:"description=可选截止时间，用 RFC3339 且带时区，例如 2026-11-25T18:00:00+08:00。没有明确时间或时区时不要猜"`
}

type updateTodoInput struct {
	ID          int64  `json:"id" jsonschema:"description=已确认的待办 ID。不确定时先用 list_todos 定位"`
	Title       string `json:"title,omitempty" jsonschema:"description=新标题，省略则不变"`
	Description string `json:"description,omitempty" jsonschema:"description=新说明，省略或传空字符串都不变，不支持清空"`
	Status      string `json:"status,omitempty" jsonschema:"description=新状态 open 待处理 / in_progress 进行中 / done 已完成 / cancelled 已取消"`
	Priority    int    `json:"priority,omitempty" jsonschema:"description=新优先级 1 高 / 2 中 / 3 低，省略则不变"`
}

type deleteTodoInput struct {
	IDs []int64 `json:"ids" jsonschema:"description=要删除的待办 ID 列表，支持一次删除多条；不确定时先用 list_todos 定位"`
	// ID 保留给模型/历史调用只传单条的情况。
	ID int64 `json:"id,omitempty" jsonschema:"description=兼容单条删除；新调用优先使用 ids"`
}

func normalizeTodoIDs(ids []int64, legacy int64) []int64 {
	seen := map[int64]struct{}{}
	out := make([]int64, 0, len(ids)+1)
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	if len(out) == 0 && legacy > 0 {
		out = append(out, legacy)
	}
	return out
}

func deleteSummary(ids []int64) string {
	if len(ids) == 1 {
		return "删除待办 #" + fmt.Sprint(ids[0])
	}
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
