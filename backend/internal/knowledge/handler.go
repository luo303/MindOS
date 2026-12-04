package knowledge

import (
	"errors"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/httpx"
)

// Handler 提供 /documents 相关接口。
type Handler struct {
	svc *Service
}

// NewHandler 创建文档 HTTP handler。
func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// updateDocumentRequest 用 nil 表示未更新字段。
type updateDocumentRequest struct {
	Title      *string   `json:"title"`
	Collection *string   `json:"collection"`
	Tags       *[]string `json:"tags"`
}

type documentListView struct {
	Items  []documentView `json:"items"`
	Total  int64          `json:"total"`
	Limit  int            `json:"limit"`
	Offset int            `json:"offset"`
}

type chunkListView struct {
	Items  []chunkView `json:"items"`
	Total  int64       `json:"total"`
	Limit  int         `json:"limit"`
	Offset int         `json:"offset"`
}

type deletedView struct {
	ID int64 `json:"id"`
}

// List 返回分页后的文档列表：GET /documents?limit=&offset=&collection=&tag=&status=。
func (h *Handler) List(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	limit, offset, err := parsePaging(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	filter, err := parseFilter(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	docs, total, err := h.svc.List(c.Request.Context(), p.UserID, filter, limit, offset)
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}

	items := make([]documentView, 0, len(docs))
	for i := range docs {
		items = append(items, newDocumentView(&docs[i]))
	}
	httpx.OK(c, documentListView{Items: items, Total: total, Limit: limit, Offset: offset})
}

// Update 局部更新文档元信息：PATCH /documents/:id。
func (h *Handler) Update(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	id, err := parseID(c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var req updateDocumentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage(
			"文档修改内容格式不正确，请检查标题、分类和标签"))
		return
	}

	doc, err := h.svc.Update(c.Request.Context(), p.UserID, id, UpdateInput{
		Title:      req.Title,
		Collection: req.Collection,
		Tags:       req.Tags,
	})
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	httpx.OK(c, newDocumentView(doc))
}

// Get 返回文档详情：GET /documents/:id。
func (h *Handler) Get(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	id, err := parseID(c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	doc, err := h.svc.Get(c.Request.Context(), p.UserID, id)
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	httpx.OK(c, newDocumentView(doc))
}

// ListChunks 返回按序号排列的分块列表。
func (h *Handler) ListChunks(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	id, err := parseID(c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	limit, offset, err := parsePaging(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}

	chunks, total, err := h.svc.ListChunks(c.Request.Context(), p.UserID, id, limit, offset)
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}

	items := make([]chunkView, 0, len(chunks))
	for i := range chunks {
		items = append(items, newChunkView(&chunks[i]))
	}
	httpx.OK(c, chunkListView{Items: items, Total: total, Limit: limit, Offset: offset})
}

// Delete 删除指定文档并返回已删除的 ID。
func (h *Handler) Delete(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	id, err := parseID(c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if err := h.svc.Delete(c.Request.Context(), p.UserID, id); err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	httpx.OK(c, deletedView{ID: id})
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

func parseID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, httpx.ErrInvalidArgument.WithMessage(
			"文档编号不合法，请返回文档列表重试")
	}
	return id, nil
}

// parsePaging 解析 limit/offset，缺省交给 ClampPaging 补默认值。
func parsePaging(c *gin.Context) (limit, offset int, err error) {
	limit, err = parseIntQuery(c, "limit")
	if err != nil {
		return 0, 0, err
	}
	offset, err = parseIntQuery(c, "offset")
	if err != nil {
		return 0, 0, err
	}
	limit, offset = ClampPaging(limit, offset)
	return limit, offset, nil
}

func parseIntQuery(c *gin.Context, key string) (int, error) {
	raw := c.Query(key)
	if raw == "" {
		return 0, nil
	}
	v, convErr := strconv.Atoi(raw)
	if convErr != nil {
		return 0, httpx.ErrInvalidArgument.WithMessage(
			"分页参数 %s 必须是整数", key)
	}
	return v, nil
}

// parseFilter 将空查询参数视为未设置筛选条件。
func parseFilter(c *gin.Context) (DocumentFilter, error) {
	var filter DocumentFilter
	if v := strings.TrimSpace(c.Query("collection")); v != "" {
		filter.Collection = &v
	}
	if v := strings.TrimSpace(c.Query("tag")); v != "" {
		filter.Tag = &v
	}
	if v := strings.TrimSpace(c.Query("status")); v != "" {
		if !isKnownStatus(v) {
			return DocumentFilter{}, httpx.ErrInvalidArgument.WithMessage(
				"文档状态筛选无效，请重新选择状态")
		}
		filter.Status = &v
	}
	return filter, nil
}

// isKnownStatus 与 documents.status 的 CHECK 约束保持一致。
func isKnownStatus(status string) bool {
	switch status {
	case StatusPending, StatusParsing, StatusIndexing, StatusReady, StatusFailed, StatusCancelling:
		return true
	default:
		return false
	}
}

// mapError 将业务错误转换为 HTTP 错误，其余错误交给 httpx.Fail。
func mapError(err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return httpx.ErrNotFound.WithMessage("文档不存在，请刷新文档列表")
	case errors.Is(err, ErrDuplicate):
		return httpx.ErrConflict.WithMessage("已存在内容相同的文档，无需重复上传")
	case errors.Is(err, ErrSourceMissing):
		return httpx.ErrConflict.WithMessage(
			"文档原文已丢失，无法重新索引。请重新导入原始文件")
	case errors.Is(err, ErrStorageUnavailable):
		return httpx.ErrServiceUnavailable.WithMessage("暂时无法访问文档存储，请稍后重试").Wrap(err)
	case errors.Is(err, ErrNoProcessing):
		return httpx.ErrConflict.WithMessage("此文档没有正在处理的任务，无需取消")
	case errors.Is(err, ErrReindexRunning):
		return httpx.ErrConflict.WithMessage("此文档正在重新索引，请等待当前任务完成")
	case errors.Is(err, ErrEmbedRunning):
		return httpx.ErrConflict.WithMessage("此文档正在生成向量，请等待当前任务完成")
	case errors.Is(err, ErrNotReady):
		return httpx.ErrConflict.WithMessage("文档还未处理完成，请等待就绪后再生成向量")
	case errors.Is(err, ErrNoChunks):
		return httpx.ErrConflict.WithMessage("文档没有可生成向量的内容，请检查原文后重新索引")
	case errors.Is(err, ErrEmbeddingNotConfigured):
		return httpx.ErrModelNotConfigured.WithMessage(
			"尚未配置向量模型，请在 .env 中补齐 EMBEDDING_API_BASE、EMBEDDING_API_KEY 和 EMBEDDING_MODEL 后重启服务")
	case errors.Is(err, ErrEmbeddingAuth),
		errors.Is(err, ErrEmbeddingBadRequest),
		errors.Is(err, ErrEmbeddingDimensionMismatch),
		errors.Is(err, ErrEmbeddingUnavailable):
		return httpx.ErrUpstreamFailed.WithMessage("%s", err.Error())
	case errors.Is(err, ErrUnsupportedType):
		return httpx.ErrUnsupportedMediaType.WithMessage(
			"仅支持 Markdown（.md、.markdown）和纯文本（.txt），请转换后上传")
	case errors.Is(err, ErrTooLarge):
		return httpx.ErrPayloadTooLarge.WithMessage("文档超出上传大小限制，请拆分后上传")
	case errors.Is(err, ErrEmptyDocument):
		return httpx.ErrInvalidArgument.WithMessage("文档内容不能为空，请添加内容后重试")
	case errors.Is(err, ErrNotUTF8):
		return httpx.ErrInvalidArgument.WithMessage("请将文件另存为 UTF-8 编码后重新上传")
	case errors.Is(err, ErrInvalidMetadata):
		return httpx.ErrInvalidArgument.WithMessage(
			"请检查文档信息：标题不能为空，分类最多 %d 字，每篇最多 %d 个标签，每个标签最多 %d 字且不能含英文逗号",
			maxCollectionRunes, maxTagsPerDocument, maxTagRunes)
	default:
		return err
	}
}
