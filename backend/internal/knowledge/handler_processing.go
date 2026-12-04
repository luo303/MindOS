package knowledge

import (
	"errors"
	"io"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/httpx"
)

// Reindex 重新切分文档：POST /documents/:id/reindex。
func (h *Handler) Reindex(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	id, err := parseID(c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	res, err := h.svc.StartReindex(c.Request.Context(), p.UserID, id)
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	httpx.Accepted(c, acceptedDocumentView{
		documentView: newDocumentView(res.Document),
		MessageID:    res.MessageID,
	})
}

// Embed 重算向量并保留已有分块及引用。
func (h *Handler) Embed(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	id, err := parseID(c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	res, err := h.svc.StartEmbed(c.Request.Context(), p.UserID, id)
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	httpx.Accepted(c, acceptedDocumentView{
		documentView: newDocumentView(res.Document),
		MessageID:    res.MessageID,
	})
}

// backfillRequest 是批量回填的入参。空 body 合法（用默认条数）。
type backfillRequest struct {
	Limit int `json:"limit"`
}

type backfillView struct {
	Enqueued  int   `json:"enqueued"`
	Skipped   int   `json:"skipped"`
	Remaining int64 `json:"remaining"`
}

// EmbedBackfill 把所有"已就绪但没按当前模型向量化"的文档批量排进队列：
// POST /documents/embeddings/backfill。
func (h *Handler) EmbedBackfill(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	var req backfillRequest
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage(
			"批量向量化参数格式不正确，请检查处理数量后重试"))
		return
	}
	res, err := h.svc.StartEmbedBackfill(c.Request.Context(), p.UserID, req.Limit)
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	httpx.OK(c, backfillView{
		Enqueued:  res.Enqueued,
		Skipped:   res.Skipped,
		Remaining: res.Remaining,
	})
}

// Cancel 返回取消请求受理后的文档状态。
func (h *Handler) Cancel(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	id, err := parseID(c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	doc, err := h.svc.CancelProcessing(c.Request.Context(), p.UserID, id)
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	httpx.OK(c, newDocumentView(doc))
}
