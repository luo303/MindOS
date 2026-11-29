package todo

import (
	"errors"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/httpx"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

type createRequest struct {
	Title       string     `json:"title" binding:"required"`
	Description string     `json:"description"`
	Priority    int        `json:"priority"`
	DueAt       *time.Time `json:"due_at"`
}

func (h *Handler) Create(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	var req createRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("请填写待办标题，并检查截止时间格式"))
		return
	}
	t, err := h.svc.Create(c.Request.Context(), p.UserID, CreateInput{
		Title:       req.Title,
		Description: req.Description,
		Priority:    req.Priority,
		DueAt:       req.DueAt,
		Source:      SourceManual,
	})
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	httpx.Created(c, t)
}

func (h *Handler) List(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	filter := Filter{Status: c.Query("status"), Limit: limit}
	if raw := c.Query("due_before"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("截止时间筛选格式不正确，请重新选择日期"))
			return
		}
		filter.DueBefore = &parsed
	}
	items, err := h.svc.List(c.Request.Context(), p.UserID, filter)
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	httpx.OK(c, gin.H{"items": items})
}

type updateRequest struct {
	Title       *string    `json:"title"`
	Description *string    `json:"description"`
	Status      *string    `json:"status"`
	Priority    *int       `json:"priority"`
	DueAt       *time.Time `json:"due_at"`
	ClearDue    bool       `json:"clear_due"`
}

func (h *Handler) Update(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	id, err := todoID(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var req updateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("待办修改内容格式不正确，请检查后重试"))
		return
	}
	t, svcErr := h.svc.Update(c.Request.Context(), p.UserID, id, UpdateInput{
		Title:       req.Title,
		Description: req.Description,
		Status:      req.Status,
		Priority:    req.Priority,
		DueAt:       req.DueAt,
		ClearDue:    req.ClearDue,
	})
	if svcErr != nil {
		httpx.Fail(c, mapError(svcErr))
		return
	}
	httpx.OK(c, t)
}

type batchDeleteRequest struct {
	IDs []int64 `json:"ids" binding:"required"`
}

func (h *Handler) BatchDelete(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	var req batchDeleteRequest
	if err := c.ShouldBindJSON(&req); err != nil || len(req.IDs) == 0 {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("请选择要删除的待办"))
		return
	}
	deleted, err := h.svc.DeleteMany(c.Request.Context(), p.UserID, req.IDs)
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	httpx.OK(c, gin.H{"deleted": deleted})
}

func (h *Handler) Delete(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	id, err := todoID(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if err := h.svc.Delete(c.Request.Context(), p.UserID, id); err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	httpx.OK(c, gin.H{"deleted": true})
}

func todoID(c *gin.Context) (int64, error) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, httpx.ErrInvalidArgument.WithMessage("待办编号不合法，请返回待办列表重试")
	}
	return id, nil
}

func mapError(err error) *httpx.Error {
	switch {
	case errors.Is(err, ErrNotFound):
		return httpx.ErrNotFound.WithMessage("待办不存在，请刷新待办列表")
	case errors.Is(err, ErrNoIDs):
		return httpx.ErrInvalidArgument.WithMessage("请选择要删除的待办")
	case errors.Is(err, ErrTooManyIDs):
		return httpx.ErrInvalidArgument.WithMessage("每次最多删除 %d 条待办，请分批操作", maxBatchDelete)
	case errors.Is(err, ErrInvalidTitle):
		return httpx.ErrInvalidArgument.WithMessage("请填写待办标题")
	case errors.Is(err, ErrTitleTooLong):
		return httpx.ErrInvalidArgument.WithMessage("待办标题最多 %d 字，请缩短后重试", maxTitleRunes)
	case errors.Is(err, ErrDescriptionTooLong):
		return httpx.ErrInvalidArgument.WithMessage("待办描述最多 %d 字，请缩短后重试", maxDescriptionRunes)
	case errors.Is(err, ErrInvalidPriority):
		return httpx.ErrInvalidArgument.WithMessage("请选择有效的待办优先级")
	case errors.Is(err, ErrInvalidStatus):
		return httpx.ErrInvalidArgument.WithMessage("请选择有效的待办状态")
	default:
		return httpx.ErrInternal.Wrap(err)
	}
}
