package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxToolPayload = 16 << 10

func ValidateArguments(schema, raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || len(raw) > maxToolPayload || !utf8.Valid(raw) {
		return nil, ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	value, err := readArgumentValue(decoder, 0)
	object, ok := value.(map[string]any)
	if err != nil || !ok {
		return nil, ErrInvalid
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, ErrInvalid
	}
	resolved, err := resolveSchema(schema)
	if err != nil || resolved.Validate(object) != nil {
		return nil, ErrInvalid
	}
	canonical, err := json.Marshal(object)
	if err != nil || len(canonical) > maxToolPayload {
		return nil, ErrInvalid
	}
	return canonical, nil
}

func readArgumentValue(decoder *json.Decoder, depth int) (any, error) {
	if depth > 32 {
		return nil, ErrInvalid
	}
	value, err := decoder.Token()
	if err != nil {
		return nil, ErrInvalid
	}
	switch value {
	case json.Delim('{'):
		object := make(map[string]any)
		for decoder.More() {
			key, err := decoder.Token()
			name, ok := key.(string)
			if err != nil || !ok || strings.ContainsRune(name, 0) {
				return nil, ErrInvalid
			}
			if _, exists := object[name]; exists {
				return nil, ErrInvalid
			}
			child, err := readArgumentValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			object[name] = child
		}
		if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
			return nil, ErrInvalid
		}
		return object, nil
	case json.Delim('['):
		items := make([]any, 0)
		for decoder.More() {
			child, err := readArgumentValue(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			items = append(items, child)
		}
		if token, err := decoder.Token(); err != nil || token != json.Delim(']') {
			return nil, ErrInvalid
		}
		return items, nil
	default:
		switch token := value.(type) {
		case json.Number:
			raw := token.String()
			if len(raw) > 128 {
				return nil, ErrInvalid
			}
			if index := strings.IndexAny(raw, "eE"); index >= 0 {
				exponent, err := strconv.Atoi(raw[index+1:])
				if err != nil || exponent < -128 || exponent > 128 {
					return nil, ErrInvalid
				}
			}
			if integer, err := token.Int64(); err == nil {
				return integer, nil
			}
			if integer, err := strconv.ParseUint(raw, 10, 64); err == nil {
				return integer, nil
			}
			number, err := token.Float64()
			if err != nil || math.Abs(number) > 1<<53 {
				return nil, ErrInvalid
			}
			return number, nil
		case string:
			if strings.ContainsRune(token, 0) {
				return nil, ErrInvalid
			}
		case json.Delim:
			return nil, ErrInvalid
		}
		return value, nil
	}
}

type PreparedCall struct {
	session remoteSession
	release func()
	name    string
	args    json.RawMessage
	token   string
	used    atomic.Bool
}

func (s *Service) Prepare(ctx context.Context, ownerID int64, binding ToolBinding, arguments json.RawMessage) (*PreparedCall, error) {
	release, err := s.AcquireCall(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	prepared := &PreparedCall{release: release}
	ready := false
	defer func() {
		if !ready {
			prepared.Close()
		}
	}()
	conn, stored, err := s.loadBinding(ctx, ownerID, binding)
	if err != nil {
		return nil, err
	}
	args, err := ValidateArguments(stored.Schema, arguments)
	if err != nil {
		return nil, err
	}
	if binding.Policy == PolicyApprovalRequired {
		args = bytes.Clone(arguments)
	}
	token, err := s.bearerToken(conn)
	if err != nil {
		return nil, err
	}
	if containsCredential(args, token) {
		return nil, ErrInvalid
	}
	session, err := s.openSession(ctx, conn.Endpoint, token)
	if err != nil {
		return nil, err
	}
	prepared.session = session
	tools, err := session.ListTools(ctx)
	if err != nil {
		return nil, err
	}
	for _, remote := range tools {
		if remote.Name != stored.Name {
			continue
		}
		candidate, err := catalogTool(remote, token)
		if err != nil || candidate.Fingerprint != stored.Fingerprint {
			return nil, ErrConflict
		}
		if err := s.ValidateBinding(ctx, ownerID, binding); err != nil {
			return nil, err
		}
		prepared.name, prepared.args, prepared.token = stored.Name, args, token
		ready = true
		return prepared, nil
	}
	return nil, ErrConflict
}

func (call *PreparedCall) Invoke(ctx context.Context) (string, bool) {
	if !call.used.CompareAndSwap(false, true) || ctx.Err() != nil {
		return "", false
	}
	result, err := call.session.CallTool(ctx, call.name, call.args)
	if err != nil || result == nil || result.IsError {
		return "", false
	}
	content := toolResultContent(result, call.token)
	if content == "" {
		content = "外部服务已确认执行，结果内容未转发。"
	}
	return content, true
}

func (call *PreparedCall) Close() {
	defer call.release()
	if call.session != nil {
		_ = call.session.Close()
	}
}

func toolResultContent(result *sdk.CallToolResult, token string) string {
	text := make([]string, 0, len(result.Content))
	for _, item := range result.Content {
		if content, ok := item.(*sdk.TextContent); ok && content != nil {
			text = append(text, content.Text)
		}
	}
	raw, err := json.Marshal(struct {
		Text       []string `json:"text,omitempty"`
		Structured any      `json:"structured,omitempty"`
	}{Text: text, Structured: result.StructuredContent})
	if err != nil || containsCredential(raw, token) {
		return ""
	}
	if len(raw) <= maxToolPayload {
		return string(raw)
	}
	const notice = "外部工具结果过长，以下为截断后的开头：\n"
	end := maxToolPayload - len(notice)
	for !utf8.RuneStart(raw[end]) {
		end--
	}
	return notice + string(raw[:end])
}
