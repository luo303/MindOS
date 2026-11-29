package todo

import (
	"fmt"
	"net/http"
	"testing"
)

func TestMapErrorExplainsInvalidPriority(t *testing.T) {
	err := mapError(fmt.Errorf("internal validation context: %w", ErrInvalidPriority))
	if err.HTTPStatus != http.StatusBadRequest || err.Code != "INVALID_ARGUMENT" || err.Message != "请选择有效的待办优先级" {
		t.Fatalf("unexpected validation error: %+v", err)
	}
}
