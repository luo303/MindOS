package chat

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/httpx"
)

// DecideApprovalBatch 是 POST /approval-batches/:id/decisions，整批认领后返回续答 SSE。
func (h *Handler) DecideApprovalBatch(c *gin.Context) {
	principal, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("审批批次编号不合法，请刷新会话"))
		return
	}
	var body struct {
		Decisions []BatchDecision `json:"decisions" binding:"required,min=1,max=12,dive"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16*1024)
	if err := c.ShouldBindJSON(&body); err != nil {
		httpx.Fail(c, mapAskError(errInvalidDecisions))
		return
	}
	writer := &sseWriter{c: c}
	if err := h.svc.DecideApprovalBatch(c.Request.Context(), principal.UserID, id, body.Decisions, writer); err != nil {
		if writer.started {
			code, message, retryable := classifyRunError(err)
			_ = writer.ErrorDetail(code, message, errorDetail(err), retryable)
			return
		}
		httpx.Fail(c, mapAskError(err))
	}
}

// CreateConversation 是 POST /conversations。
type createConversationRequest struct {
	Title string `json:"title"`
}

func (h *Handler) CreateConversation(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	var req createConversationRequest
	// 标题可以完全省略，所以不用 binding:"required"。
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("会话信息格式不正确，请检查后重试"))
		return
	}
	conv, err := h.svc.CreateConversation(c.Request.Context(), p.UserID, req.Title)
	if err != nil {
		httpx.Fail(c, httpx.ErrInternal.Wrap(err))
		return
	}
	httpx.Created(c, conv)
}

// ListConversations 是 GET /conversations。
func (h *Handler) ListConversations(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	items, err := h.svc.ListConversations(c.Request.Context(), p.UserID)
	if err != nil {
		httpx.Fail(c, httpx.ErrInternal.Wrap(err))
		return
	}
	httpx.OK(c, gin.H{"items": items})
}

// GetConversation 是 GET /conversations/:id。
func (h *Handler) GetConversation(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	id, ok := conversationID(c)
	if !ok {
		return
	}
	conv, err := h.svc.GetConversation(c.Request.Context(), p.UserID, id)
	if err != nil {
		httpx.Fail(c, mapAskError(err))
		return
	}
	httpx.OK(c, conv)
}

// DeleteConversation 是 DELETE /conversations/:id。
func (h *Handler) DeleteConversation(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	id, ok := conversationID(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteConversation(c.Request.Context(), p.UserID, id); err != nil {
		httpx.Fail(c, mapAskError(err))
		return
	}
	httpx.OK(c, gin.H{"deleted": true})
}

// ListApprovals 是 GET /approvals?status=pending&conversation_id=。
func (h *Handler) ListApprovals(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	conversationID, _ := strconv.ParseInt(c.Query("conversation_id"), 10, 64)
	items, err := h.svc.ListApprovals(c.Request.Context(), p.UserID, conversationID, c.Query("status"))
	if err != nil {
		httpx.Fail(c, httpx.ErrInternal.Wrap(err))
		return
	}
	httpx.OK(c, gin.H{"items": items})
}

type approvalDecisionRequest struct {
	Decision string `json:"decision" binding:"required"`
}

// DecideApproval 是 POST /approvals/:id/decision。
//
// 响应是 SSE：批准后 Resume 的每个 delta 直接推给前端，不再等整段回答。
func (h *Handler) DecideApproval(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("审批编号不合法，请刷新审批列表"))
		return
	}
	var req approvalDecisionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("请选择批准或拒绝"))
		return
	}
	if req.Decision != "approve" && req.Decision != "reject" {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("请选择批准或拒绝"))
		return
	}
	writer := &sseWriter{c: c}
	_, err = h.svc.DecideApproval(c.Request.Context(), p.UserID, id, req.Decision == "approve", writer)
	if err == nil {
		return
	}
	if writer.started {
		code, message, retryable := classifyRunError(err)
		_ = writer.ErrorDetail(code, message, errorDetail(err), retryable)
		return
	}
	httpx.Fail(c, mapAskError(err))
}

// ListMessages 是 GET /conversations/:id/messages。
func (h *Handler) ListMessages(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	id, ok := conversationID(c)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	before, _ := strconv.Atoi(c.Query("before_seq"))
	items, err := h.svc.ListMessages(c.Request.Context(), p.UserID, id, limit, before)
	if err != nil {
		httpx.Fail(c, mapAskError(err))
		return
	}
	httpx.OK(c, gin.H{"items": items})
}

// PostMessage 是 POST /conversations/:id/messages，SSE 流式回答。
func (h *Handler) PostMessage(c *gin.Context) {
	p, ok := auth.PrincipalFrom(c)
	if !ok {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return
	}
	id, ok := conversationID(c)
	if !ok {
		return
	}
	var req askRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("请输入问题后再发送"))
		return
	}

	writer := &sseWriter{c: c}
	err := h.svc.AskInConversation(c.Request.Context(), p.UserID, id, AskInput{
		Question:    req.Question,
		ChatModelID: req.ChatModelID,
	}, writer)
	if err == nil {
		return
	}
	if writer.started {
		_ = writer.Error("internal", "回答过程中出错，请重试", true)
		return
	}
	httpx.Fail(c, mapAskError(err))
}

// conversationID 解析路径参数；非法时直接写 400 并返回 false。
func conversationID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.Fail(c, httpx.ErrInvalidArgument.WithMessage("会话编号不合法，请重新选择会话"))
		return 0, false
	}
	return id, true
}
