package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	protocolVersion  = "2025-11-25"
	maxTools         = 100
	maxPages         = 100
	maxArgumentBytes = 16 << 10
	maxTokenBytes    = 4096
)

var supportedProtocolVersions = []string{"2024-11-05", "2025-03-26", "2025-06-18", protocolVersion}

var (
	ErrProtocol        = errors.New("unsupported MCP protocol version or capabilities")
	ErrProtocolVersion = fmt.Errorf("unsupported MCP server protocol version: %w", ErrProtocol)
	ErrToolsCapability = fmt.Errorf("missing MCP server tools capability: %w", ErrProtocol)
	ErrInvalidToken    = errors.New("invalid MCP bearer token")
	ErrInvalidToolCall = errors.New("invalid MCP tool call")
	ErrToolDirectory   = errors.New("invalid or oversized MCP tool directory")
)

func SupportedProtocolVersions() []string {
	return slices.Clone(supportedProtocolVersions)
}

type ProtocolVersionError struct {
	version string
	missing bool
}

func NewProtocolVersionError(version string) *ProtocolVersionError {
	failure := &ProtocolVersionError{missing: version == ""}
	if len(version) == len(time.DateOnly) {
		if parsed, err := time.Parse(time.DateOnly, version); err == nil && parsed.Format(time.DateOnly) == version {
			failure.version = version
		}
	}
	return failure
}

func (failure *ProtocolVersionError) Error() string {
	if failure.version != "" {
		return "unsupported MCP server protocol version: " + failure.version
	}
	if failure.missing {
		return "MCP server did not return a protocol version"
	}
	return "MCP server returned an unrecognized protocol version"
}

func (failure *ProtocolVersionError) Unwrap() error   { return ErrProtocolVersion }
func (failure *ProtocolVersionError) Version() string { return failure.version }
func (failure *ProtocolVersionError) Missing() bool   { return failure.missing }

type Session struct {
	session   *sdk.ClientSession
	transport *http.Transport
}

type directoryCountKey struct{}

func (client *Client) Connect(ctx context.Context, address, token string) (*Session, error) {
	endpoint, err := NormalizeEndpoint(address)
	if err != nil {
		return nil, err
	}
	if len(token) > maxTokenBytes || strings.ContainsFunc(token, func(char rune) bool { return char <= ' ' || char > '~' }) {
		return nil, ErrInvalidToken
	}
	ctx, cancel, limitHit := operation(ctx)
	defer cancel()
	httpClient, transport := client.newHTTPClient(endpoint, token)
	protocolClient := sdk.NewClient(&sdk.Implementation{Name: "MindOS", Version: "1"}, &sdk.ClientOptions{
		Capabilities:   &sdk.ClientCapabilities{},
		MultiRoundTrip: &sdk.MultiRoundTripOptions{Disabled: true},
	})
	protocolClient.AddReceivingMiddleware(rejectReverseCalls)
	protocolClient.AddSendingMiddleware(validateResults)
	session, err := protocolClient.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           httpClient,
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
		MaxEventSize:         maxResponseBytes,
	}, &sdk.ClientSessionOptions{ProtocolVersion: protocolVersion})
	if err != nil {
		transport.CloseIdleConnections()
		return nil, safeError(ctx, limitHit, err)
	}
	return &Session{session: session, transport: transport}, nil
}

func (session *Session) ListTools(ctx context.Context) ([]*sdk.Tool, error) {
	ctx, cancel, limitHit := operation(ctx)
	defer cancel()
	tools := make([]*sdk.Tool, 0)
	names, cursors := make(map[string]struct{}), make(map[string]struct{})
	cursor := ""
	for range maxPages {
		beforeFilter := -1
		pageCtx := context.WithValue(ctx, directoryCountKey{}, &beforeFilter)
		result, err := session.session.ListTools(pageCtx, &sdk.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, safeError(ctx, limitHit, err)
		}
		if result == nil || len(result.Tools) != beforeFilter || len(tools)+len(result.Tools) > maxTools {
			return nil, ErrToolDirectory
		}
		for _, tool := range result.Tools {
			if _, exists := names[tool.Name]; exists {
				return nil, ErrToolDirectory
			}
			names[tool.Name] = struct{}{}
			tools = append(tools, tool)
		}
		cursor = result.NextCursor
		if cursor == "" {
			return tools, nil
		}
		if _, exists := cursors[cursor]; exists {
			return nil, ErrToolDirectory
		}
		cursors[cursor] = struct{}{}
	}
	return nil, ErrToolDirectory
}

func (session *Session) CallTool(ctx context.Context, name string, arguments json.RawMessage) (*sdk.CallToolResult, error) {
	if len(arguments) == 0 {
		arguments = json.RawMessage("{}")
	}
	var object map[string]json.RawMessage
	if name == "" || len(arguments) > maxArgumentBytes || json.Unmarshal(arguments, &object) != nil || object == nil {
		return nil, ErrInvalidToolCall
	}
	ctx, cancel, limitHit := operation(ctx)
	defer cancel()
	result, err := session.session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		return nil, safeError(ctx, limitHit, err)
	}
	return result, nil
}

func rejectReverseCalls(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		if method != "ping" && !strings.HasPrefix(method, "notifications/") {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "client method not supported"}
		}
		return next(ctx, method, req)
	}
}

func validateResults(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		result, err := next(ctx, method, req)
		if err != nil {
			return nil, err
		}
		switch method {
		case "initialize":
			info := result.(*sdk.InitializeResult)
			if !slices.Contains(supportedProtocolVersions, info.ProtocolVersion) {
				return nil, NewProtocolVersionError(info.ProtocolVersion)
			}
			if info.Capabilities == nil || info.Capabilities.Tools == nil {
				return nil, ErrToolsCapability
			}
		case "tools/list":
			directory := result.(*sdk.ListToolsResult)
			if directory.Tools == nil || len(directory.Tools) > maxTools {
				return nil, ErrToolDirectory
			}
			for _, tool := range directory.Tools {
				if tool == nil || tool.Name == "" || tool.InputSchema == nil {
					return nil, ErrToolDirectory
				}
			}
			if count, ok := ctx.Value(directoryCountKey{}).(*int); ok {
				*count = len(directory.Tools)
			}
		case "tools/call":
			toolResult := result.(*sdk.CallToolResult)
			if toolResult.NeedsInput() || toolResult.InputRequests != nil || toolResult.RequestState != "" ||
				(len(toolResult.Content) == 0 && toolResult.StructuredContent == nil) {
				return nil, ErrProtocol
			}
		}
		return result, nil
	}
}

func (session *Session) Close() error {
	defer session.transport.CloseIdleConnections()
	if err := session.session.Close(); err != nil {
		return safeError(context.Background(), nil, err)
	}
	return nil
}

func operation(ctx context.Context) (context.Context, context.CancelFunc, *atomic.Bool) {
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	limitHit := new(atomic.Bool)
	return context.WithValue(ctx, responseLimitKey{}, limitHit), cancel, limitHit
}

func safeError(ctx context.Context, limitHit *atomic.Bool, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if limitHit != nil && limitHit.Load() {
		return ErrResponseLimit
	}
	var version *ProtocolVersionError
	if errors.As(err, &version) {
		return version
	}
	for _, failure := range []error{
		ErrProtocolVersion, ErrToolsCapability, ErrProtocol, ErrToolDirectory, ErrResponseLimit, ErrRedirect, ErrDestinationBlocked,
		ErrUnauthorized, ErrAuthentication, ErrRateLimited, context.Canceled, context.DeadlineExceeded,
	} {
		if errors.Is(err, failure) {
			return failure
		}
	}
	return ErrUnavailable
}
