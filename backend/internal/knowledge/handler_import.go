package knowledge

import (
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/httpx"
)

type createNoteRequest struct {
	Title      string   `json:"title"`
	Content    string   `json:"content"`
	Collection string   `json:"collection"`
	Tags       []string `json:"tags"`
}

type importedDocumentView struct {
	acceptedDocumentView
	Existed bool `json:"existed"`
}

// CreateFile 处理 multipart 上传：POST /documents，字段名 file。
func (h *Handler) CreateFile(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	fileHeader, err := c.FormFile("file")
	if err != nil {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage(
			"请选择要上传的文件"))
		return
	}
	f, err := fileHeader.Open()
	if err != nil {
		httpx.Fail(c, httpx.ErrInternal.Wrap(err))
		return
	}
	defer f.Close()

	res, err := h.svc.StartFileImport(c.Request.Context(), p.UserID, FileInput{
		Filename:   fileHeader.Filename,
		Content:    f,
		Collection: c.PostForm("collection"),
		// 表单中用逗号分隔标签。
		Tags: splitCSV(c.PostForm("tags")),
	})
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	respondImported(c, res)
}

// CreateNote 处理笔记导入：POST /documents/note。
func (h *Handler) CreateNote(c *gin.Context) {
	p, ok := principal(c)
	if !ok {
		return
	}
	var req createNoteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage(
			"笔记格式不正确，请填写标题和内容后重试"))
		return
	}

	res, err := h.svc.StartNoteImport(c.Request.Context(), p.UserID, NoteInput{
		Title:      req.Title,
		Content:    req.Content,
		Collection: req.Collection,
		Tags:       req.Tags,
	})
	if err != nil {
		httpx.Fail(c, mapError(err))
		return
	}
	respondImported(c, res)
}

// respondImported 对重复导入返回 200，对新受理的导入返回 202。
func respondImported(c *gin.Context, res *ImportResult) {
	view := importedDocumentView{
		acceptedDocumentView: acceptedDocumentView{
			documentView: newDocumentView(res.Document),
			MessageID:    res.MessageID,
		},
		Existed: res.Existed,
	}
	if res.Existed {
		httpx.OK(c, view)
		return
	}
	httpx.Accepted(c, view)
}

// splitCSV 拆分表单标签，去空白与校验由服务层处理。
func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return strings.Split(raw, ",")
}
