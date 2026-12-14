package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/luo303/mindos/backend/internal/auth"
)

func TestSetPermissionHTTPContract(t *testing.T) {
	svc, _, owner, other := setupMCP(t)
	c := createConnection(t, svc, owner)
	read := remoteTool("read", "读取")
	read.Annotations = &sdk.ToolAnnotations{ReadOnlyHint: true}
	svc.openSession = func(context.Context, string, string) (remoteSession, error) {
		return catalogSession{list: func(context.Context) ([]*sdk.Tool, error) {
			return []*sdk.Tool{read}, nil
		}}, nil
	}
	if _, err := svc.Refresh(t.Context(), owner, c.ID); err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		auth.SetPrincipal(c, auth.Principal{UserID: owner})
		c.Next()
	})
	engine.PUT("/connections/:id/permission", NewHandler(svc).SetPermission)
	call := func(id int64, body string) *httptest.ResponseRecorder {
		t.Helper()
		res := httptest.NewRecorder()
		engine.ServeHTTP(res, httptest.NewRequest(http.MethodPut, "/connections/"+strconv.FormatInt(id, 10)+"/permission", strings.NewReader(body)))
		return res
	}
	ok := call(c.ID, `{"mode":"read_only"}`)
	var envelope struct {
		Code string         `json:"code"`
		Data ConnectionView `json:"data"`
	}
	if err := json.Unmarshal(ok.Body.Bytes(), &envelope); err != nil || ok.Code != http.StatusOK ||
		envelope.Code != "OK" || envelope.Data.Permission != PermissionReadOnly {
		t.Fatalf("permission response = %s (status %d, err %v)", ok.Body, ok.Code, err)
	}
	for _, testCase := range []struct {
		name   string
		id     int64
		body   string
		status int
		code   string
	}{
		{name: "unknown mode", id: c.ID, body: `{"mode":"unknown"}`, status: http.StatusBadRequest, code: "INVALID_ARGUMENT"},
		{name: "cross account", id: createConnection(t, svc, other).ID, body: `{"mode":"all"}`, status: http.StatusNotFound, code: "NOT_FOUND"},
		{name: "no tools", id: createConnection(t, svc, owner).ID, body: `{"mode":"all"}`, status: http.StatusBadRequest, code: "INVALID_ARGUMENT"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			res := call(testCase.id, testCase.body)
			var failure struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(res.Body.Bytes(), &failure); err != nil || res.Code != testCase.status || failure.Code != testCase.code {
				t.Fatalf("response = %s (status %d, err %v)", res.Body, res.Code, err)
			}
		})
	}
}
