package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/httpx"
	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) List(c *gin.Context) {
	owner, ok := h.owner(c)
	if !ok {
		return
	}
	items, err := h.svc.List(c.Request.Context(), owner)
	if err != nil {
		httpx.Fail(c, httpError(err))
		return
	}
	httpx.OK(c, gin.H{"items": items})
}

func (h *Handler) Create(c *gin.Context) {
	owner, ok := h.owner(c)
	if !ok {
		return
	}
	var in CreateInput
	if !decodeRequest(c, &in, false) {
		return
	}
	view, err := h.svc.Create(c.Request.Context(), owner, in)
	if err != nil {
		httpx.Fail(c, httpError(err))
		return
	}
	httpx.Created(c, view)
}

func (h *Handler) Update(c *gin.Context) {
	owner, id, ok := h.connection(c)
	if !ok {
		return
	}
	var in UpdateInput
	if !decodeRequest(c, &in, false) {
		return
	}
	view, err := h.svc.Update(c.Request.Context(), owner, id, in)
	if err != nil {
		httpx.Fail(c, httpError(err))
		return
	}
	httpx.OK(c, view)
}

func (h *Handler) Delete(c *gin.Context) {
	owner, id, ok := h.connection(c)
	if !ok {
		return
	}
	if err := h.svc.Delete(c.Request.Context(), owner, id); err != nil {
		httpx.Fail(c, httpError(err))
		return
	}
	httpx.OK(c, gin.H{"id": id})
}

func (h *Handler) Refresh(c *gin.Context) {
	owner, id, ok := h.connection(c)
	if !ok || !decodeRequest(c, &struct{}{}, true) {
		return
	}
	view, err := h.svc.Refresh(c.Request.Context(), owner, id)
	if err != nil {
		httpx.Fail(c, httpError(err))
		return
	}
	httpx.OK(c, view)
}

func (h *Handler) SetPolicy(c *gin.Context) {
	owner, id, ok := h.connection(c)
	if !ok {
		return
	}
	toolID, ok := requestID(c, "toolID")
	if !ok {
		return
	}
	var in struct {
		Policy  Policy `json:"policy"`
		Version int64  `json:"version"`
	}
	if !decodeRequest(c, &in, false) {
		return
	}
	view, err := h.svc.SetPolicy(c.Request.Context(), owner, id, toolID, in.Version, in.Policy)
	if err != nil {
		httpx.Fail(c, httpError(err))
		return
	}
	httpx.OK(c, view)
}

func (h *Handler) owner(c *gin.Context) (int64, bool) {
	p, ok := auth.PrincipalFrom(c)
	if !ok || p.UserID <= 0 {
		httpx.Fail(c, httpx.ErrAuthRequired)
		return 0, false
	}
	if !h.svc.enabled {
		httpx.Fail(c, httpError(ErrDisabled))
		return 0, false
	}
	return p.UserID, true
}

func (h *Handler) connection(c *gin.Context) (ownerID, connectionID int64, ok bool) {
	ownerID, ok = h.owner(c)
	if !ok {
		return 0, 0, false
	}
	connectionID, ok = requestID(c, "id")
	return ownerID, connectionID, ok
}

func requestID(c *gin.Context, param string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(param), 10, 64)
	if err != nil || id <= 0 {
		httpx.Fail(c, httpx.ErrInvalidArgument)
		return 0, false
	}
	return id, true
}

func decodeRequest(c *gin.Context, dst any, optional bool) bool {
	body := http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	err := decoder.Decode(dst)
	if optional && err == io.EOF {
		return true
	}
	if err == nil {
		err = decoder.Decode(new(any))
		if err == io.EOF {
			return true
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		httpx.Fail(c, httpx.ErrPayloadTooLarge)
	} else {
		httpx.Fail(c, httpx.ErrInvalidArgument)
	}
	return false
}

func httpError(err error) *httpx.Error {
	// httpx logs the error it receives. Provide only host-defined codes and
	// messages, since SQL and remote errors can carry request or response data.
	switch {
	case errors.Is(err, ErrDisabled):
		return &httpx.Error{Code: "MCP_DISABLED", Message: "此部署尚未启用 MCP", HTTPStatus: http.StatusServiceUnavailable}
	case errors.Is(err, ErrNotFound):
		return httpx.ErrNotFound
	case errors.Is(err, ErrConflict):
		return httpx.ErrConflict.WithMessage("MCP 配置或工具授权已变更，请刷新页面后重试")
	case errors.Is(err, errEndpointCredential):
		return httpx.ErrInvalidArgument.WithMessage("更换地址时请明确替换或清除已保存的 Bearer 令牌")
	case errors.Is(err, ErrInvalid):
		return httpx.ErrInvalidArgument.WithMessage("请检查 MCP 连接配置、工具版本和授权策略")
	case errors.Is(err, ErrCredential):
		return &httpx.Error{Code: "MCP_CREDENTIAL_UNAVAILABLE", Message: "无法读取已保存的凭据，请重新填写", HTTPStatus: http.StatusInternalServerError}
	case errors.Is(err, ErrBusy):
		return &httpx.Error{Code: "MCP_BUSY", Message: "当前账号的 MCP 操作已达并发上限，请稍后重试", HTTPStatus: http.StatusTooManyRequests}
	case errors.Is(err, platformmcp.ErrAuthentication):
		return &httpx.Error{Code: "MCP_UPSTREAM_AUTH", Message: "MCP 服务拒绝了认证，请检查连接凭据", HTTPStatus: http.StatusBadGateway}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return &httpx.Error{Code: "MCP_TIMEOUT", Message: "MCP 刷新已取消或超时", HTTPStatus: http.StatusGatewayTimeout}
	case errors.Is(err, platformmcp.ErrRateLimited):
		return &httpx.Error{Code: "MCP_UPSTREAM_RATE_LIMIT", Message: "MCP 服务请求频率已达上限，请稍后重试", HTTPStatus: http.StatusBadGateway}
	case errors.Is(err, platformmcp.ErrInvalidEndpoint), errors.Is(err, platformmcp.ErrDestinationBlocked),
		errors.Is(err, platformmcp.ErrRedirect):
		return &httpx.Error{Code: "MCP_UPSTREAM_DESTINATION", Message: "MCP 服务地址未通过公网 HTTPS 检查", HTTPStatus: http.StatusBadGateway}
	case errors.Is(err, platformmcp.ErrToolDirectory), errors.Is(err, platformmcp.ErrResponseLimit),
		errors.Is(err, platformmcp.ErrProtocol):
		return &httpx.Error{Code: "MCP_UPSTREAM_CATALOG", Message: "MCP 工具目录或协议无效，或响应超出上限", HTTPStatus: http.StatusBadGateway}
	case errors.Is(err, platformmcp.ErrUnavailable):
		return &httpx.Error{Code: "MCP_UPSTREAM_UNAVAILABLE", Message: "无法连接 MCP 服务，请检查服务地址和状态", HTTPStatus: http.StatusBadGateway}
	default:
		return httpx.ErrInternal
	}
}
