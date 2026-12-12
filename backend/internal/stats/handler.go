package stats

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/httpx"
)

// Handler 提供统计接口。
type Handler struct {
	repo *Repository
}

func NewHandler(repo *Repository) *Handler {
	return &Handler{repo: repo}
}

// principal 在缺少鉴权上下文时返回 401。
func principal(c *gin.Context) (auth.Principal, bool) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return auth.Principal{}, false
	}
	return p, true
}

// Overview 返回工作台聚合统计。
// GET /api/v1/stats/overview
func (h *Handler) Overview(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	stats, err := h.repo.Overview(c.Request.Context(), p.UserID)
	if err != nil {
		httpx.Abort(c, httpx.ErrInternal.Wrap(err))
		return
	}
	httpx.OK(c, stats)
}

// QASeries 返回问答质量时间序列。
// GET /api/v1/stats/qa?days=14
func (h *Handler) QASeries(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	days := 14
	if v := c.Query("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 90 {
			days = n
		}
	}
	points, err := h.repo.QASeries(c.Request.Context(), p.UserID, days)
	if err != nil {
		httpx.Abort(c, httpx.ErrInternal.Wrap(err))
		return
	}
	httpx.OK(c, gin.H{"series": points})
}

// Knowledge 返回知识库统计。
// GET /api/v1/stats/knowledge
func (h *Handler) Knowledge(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	stats, err := h.repo.Knowledge(c.Request.Context(), p.UserID)
	if err != nil {
		httpx.Abort(c, httpx.ErrInternal.Wrap(err))
		return
	}
	httpx.OK(c, stats)
}

// Memory 返回记忆统计。
// GET /api/v1/stats/memory
func (h *Handler) Memory(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	stats, err := h.repo.Memory(c.Request.Context(), p.UserID)
	if err != nil {
		httpx.Abort(c, httpx.ErrInternal.Wrap(err))
		return
	}
	httpx.OK(c, stats)
}

// Activity 返回活动流。
// GET /api/v1/activity?limit=50
func (h *Handler) Activity(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	limit := 50
	if v := c.Query("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	items, err := h.repo.Activity(c.Request.Context(), p.UserID, limit)
	if err != nil {
		httpx.Abort(c, httpx.ErrInternal.Wrap(err))
		return
	}
	httpx.OK(c, gin.H{"items": items})
}
