package mcp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
)

const (
	maxCatalogTools     = 100
	maxToolNameBytes    = 256
	maxDescriptionBytes = 1024
	maxSchemaBytes      = 16 << 10
)

var errUnsupportedSchema = errors.New("unsupported MCP tool input schema")

func catalogTool(remote *sdk.Tool, token string) (tool, error) {
	if remote == nil || remote.Name == "" || len(remote.Name) > maxToolNameBytes ||
		!utf8.ValidString(remote.Name) || strings.ContainsFunc(remote.Name, unicode.IsControl) {
		return tool{}, platformmcp.ErrToolDirectory
	}
	input, err := canonicalJSON(remote.InputSchema)
	if err != nil {
		return tool{}, platformmcp.ErrToolDirectory
	}
	output, err := canonicalJSON(remote.OutputSchema)
	if err != nil {
		return tool{}, platformmcp.ErrToolDirectory
	}
	annotations, err := json.Marshal(remote.Annotations)
	if err != nil {
		return tool{}, platformmcp.ErrToolDirectory
	}
	// Hash the full definition, including text truncated for display, so a
	// changed description or capability always requires fresh authorization.
	fields := []any{remote.Name, remote.Title, remote.Description, input, output, json.RawMessage(annotations)}
	definition, err := json.Marshal(fields)
	if err != nil || containsCredential(definition, token) {
		return tool{}, platformmcp.ErrToolDirectory
	}
	hash := sha256.Sum256(definition)

	candidate := tool{
		Name: remote.Name, Description: boundedText(remote.Description),
		Fingerprint: hex.EncodeToString(hash[:]), Version: 1, Policy: PolicyDisabled,
	}
	if remote.Annotations != nil {
		hints := *remote.Annotations
		hints.Title = boundedText(hints.Title)
		candidate.Annotations, err = json.Marshal(hints)
		if err != nil {
			return tool{}, platformmcp.ErrToolDirectory
		}
		// In a published annotations object, the SDK represents an omitted
		// readOnlyHint as false, the MCP default. No annotations means unknown.
		candidate.BlocksTrustedRead = !hints.ReadOnlyHint || hints.DestructiveHint != nil && *hints.DestructiveHint
	}
	if _, err := resolveSchema(input); err != nil {
		candidate.UnsupportedReason = "unsupported_input_schema"
	} else {
		candidate.Schema = input
	}
	return candidate, nil
}

func canonicalJSON(value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var document any
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}
	return json.Marshal(document)
}

func containsCredential(document []byte, token string) bool {
	if token == "" {
		return false
	}
	quoted, _ := json.Marshal(token)
	if len(token) < 8 {
		return bytes.Contains(document, quoted)
	}
	return bytes.Contains(document, quoted[1:len(quoted)-1])
}

func boundedText(value string) string {
	value = strings.ReplaceAll(value, "\x00", "")
	if len(value) <= maxDescriptionBytes {
		return value
	}
	end := maxDescriptionBytes
	for !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end]
}

// resolveSchema is shared with local argument validation. Resolve's nil loader
// prevents network access. Bound the schema walk and reference expansion before
// passing it to the validator, whose reference validation is recursive.
func resolveSchema(raw json.RawMessage) (*jsonschema.Resolved, error) {
	var root map[string]any
	if len(raw) > maxSchemaBytes || bytes.Contains(raw, []byte(`\u0000`)) ||
		json.Unmarshal(raw, &root) != nil || root["type"] != "object" {
		return nil, errUnsupportedSchema
	}
	remaining := 512
	if !checkSchema(root, root, 0, &remaining) {
		return nil, errUnsupportedSchema
	}
	var schema jsonschema.Schema
	if json.Unmarshal(raw, &schema) != nil {
		return nil, errUnsupportedSchema
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return nil, errUnsupportedSchema
	}
	return resolved, nil
}

func checkSchema(node any, root map[string]any, depth int, remaining *int) bool {
	(*remaining)--
	if depth > 32 || *remaining < 0 {
		return false
	}
	switch node := node.(type) {
	case bool:
		return true
	case map[string]any:
		for keyword, child := range node {
			switch keyword {
			case "$dynamicRef", "$recursiveRef", "$vocabulary":
				return false
			case "$id", "$schema":
				if depth != 0 {
					return false
				}
			case "$ref":
				ref, ok := child.(string)
				if !ok || !checkSchema(localSchemaRef(root, ref), root, depth+1, remaining) {
					return false
				}
			case "$defs", "definitions", "properties", "patternProperties", "dependentSchemas", "dependencies":
				children, ok := child.(map[string]any)
				if !ok {
					return false
				}
				for _, sub := range children {
					if _, names := sub.([]any); keyword == "dependencies" && names {
						continue
					}
					if !checkSchema(sub, root, depth+1, remaining) {
						return false
					}
				}
			case "allOf", "anyOf", "oneOf", "prefixItems", "items",
				"additionalItems", "unevaluatedItems", "contains", "additionalProperties",
				"unevaluatedProperties", "propertyNames", "if", "then", "else", "not", "contentSchema":
				if !checkSchema(child, root, depth+1, remaining) {
					return false
				}
			}
		}
		return true
	case []any:
		for _, sub := range node {
			if !checkSchema(sub, root, depth+1, remaining) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func localSchemaRef(root map[string]any, ref string) any {
	if !strings.HasPrefix(ref, "#/") {
		return nil
	}
	path, err := url.PathUnescape(strings.TrimPrefix(ref, "#/"))
	if err != nil {
		return nil
	}
	var value any = root
	for part := range strings.SplitSeq(path, "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch node := value.(type) {
		case map[string]any:
			value = node[part]
		case []any:
			index, err := strconv.Atoi(part)
			if err != nil || index < 0 || index >= len(node) {
				return nil
			}
			value = node[index]
		default:
			return nil
		}
	}
	return value
}
