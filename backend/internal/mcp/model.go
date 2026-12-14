package mcp

import (
	"encoding/json"
	"strconv"
	"time"
)

type Policy string

const (
	PolicyDisabled         Policy = "disabled"
	PolicyApprovalRequired Policy = "approval_required"
	PolicyTrustedRead      Policy = "trusted_read"
	PolicyTrustedAll       Policy = "trusted_all"
)

// Permission 是从当前工具策略派生的连接级权限摘要，不是独立持久化状态。
type Permission string

const (
	PermissionAlwaysAsk Permission = "always_ask"
	PermissionReadOnly  Permission = "read_only"
	PermissionAll       Permission = "all"
	PermissionCustom    Permission = "custom"
	PermissionUnset     Permission = "unset"
)

// ToolBinding is the credential-free snapshot of one tool authorized for a turn.
type ToolBinding struct {
	ConnectionID      int64           `json:"connection_id"`
	ConnectionVersion int64           `json:"connection_version"`
	ToolID            int64           `json:"tool_id"`
	ToolVersion       int64           `json:"tool_version"`
	Fingerprint       string          `json:"fingerprint"`
	Name              string          `json:"name"`
	ConnectionName    string          `json:"connection_name"`
	Endpoint          string          `json:"endpoint"`
	Description       string          `json:"description"`
	Schema            json.RawMessage `json:"schema"`
	Policy            Policy          `json:"policy"`
}

// ModelName uses only host-assigned IDs. Two positive int64 IDs fit within the
// model's 64-character limit, and the prefix reserves a namespace for MCP.
func (b ToolBinding) ModelName() string {
	return "mcp_" + strconv.FormatInt(b.ConnectionID, 10) + "_" + strconv.FormatInt(b.ToolID, 10)
}

type connection struct {
	ID                int64
	OwnerID           int64
	Name              string
	Endpoint          string
	BearerCipher      []byte
	Provider          *int64 `gorm:"column:provider"`
	AuthMode          string
	OAuthClientID     string     `gorm:"column:oauth_client_id"`
	OAuthIssuer       string     `gorm:"column:oauth_issuer"`
	OAuthSecretCipher []byte     `gorm:"column:oauth_secret_cipher"`
	OAuthGrantCipher  []byte     `gorm:"column:oauth_grant_cipher"`
	OAuthRefreshUntil *time.Time `gorm:"column:oauth_refresh_until"`
	Enabled           bool
	Version           int64
	CatalogVersion    int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func (connection) TableName() string { return "mcp_connections" }

type tool struct {
	ID                int64
	OwnerID           int64
	ConnectionID      int64
	Name              string
	Description       string
	Schema            json.RawMessage `gorm:"column:input_schema;serializer:json"`
	Annotations       json.RawMessage `gorm:"serializer:json"`
	Fingerprint       string
	Version           int64
	Policy            Policy
	UnsupportedReason string
	BlocksTrustedRead bool
}

func (tool) TableName() string { return "mcp_tools" }

type ConnectionView struct {
	ID                   int64      `json:"id"`
	Name                 string     `json:"name"`
	Endpoint             string     `json:"endpoint"`
	Provider             *int64     `json:"provider,omitempty"`
	Enabled              bool       `json:"enabled"`
	Version              int64      `json:"version"`
	HasBearerToken       bool       `json:"has_bearer_token"`
	AuthMode             string     `json:"auth_mode"`
	OAuthClientID        string     `json:"oauth_client_id,omitempty"`
	OAuthIssuer          string     `json:"oauth_issuer,omitempty"`
	OAuthHasClientSecret bool       `json:"oauth_has_client_secret,omitempty"`
	OAuthStatus          string     `json:"oauth_status,omitempty"`
	Permission           Permission `json:"permission"`
	Tools                []ToolView `json:"tools"`
}

type ToolView struct {
	ID                 int64           `json:"id"`
	Name               string          `json:"name"`
	Description        string          `json:"description"`
	Schema             json.RawMessage `json:"input_schema,omitempty"`
	Annotations        json.RawMessage `json:"annotations,omitempty"`
	Fingerprint        string          `json:"fingerprint"`
	Version            int64           `json:"version"`
	Policy             Policy          `json:"policy"`
	UnsupportedReason  string          `json:"unsupported_reason,omitempty"`
	TrustedReadAllowed bool            `json:"trusted_read_allowed"`
}

func (c connection) view(tools []tool) ConnectionView {
	views := make([]ToolView, 0, len(tools))
	for _, t := range tools {
		views = append(views, t.view())
	}
	return ConnectionView{
		ID: c.ID, Name: c.Name, Endpoint: c.Endpoint, Enabled: c.Enabled,
		Version: c.Version, HasBearerToken: len(c.BearerCipher) != 0, Tools: views, Provider: c.Provider,
		AuthMode: c.AuthMode, OAuthClientID: c.OAuthClientID, OAuthIssuer: c.OAuthIssuer,
		OAuthHasClientSecret: len(c.OAuthSecretCipher) != 0, OAuthStatus: c.oauthStatus(),
		Permission: permissionFor(tools),
	}
}

// permissionFor 忽略 unsupported 工具，因为预设不会改变它们的禁用状态。
func permissionFor(tools []tool) Permission {
	supported := 0
	allAsk, allTrusted, readOnly := true, true, true
	for _, t := range tools {
		if t.UnsupportedReason != "" || len(t.Schema) == 0 {
			continue
		}
		supported++
		if t.Policy != PolicyApprovalRequired {
			allAsk = false
		}
		if t.Policy != PolicyTrustedAll {
			allTrusted = false
		}
		if t.BlocksTrustedRead {
			if t.Policy != PolicyApprovalRequired {
				readOnly = false
			}
		} else if t.Policy != PolicyTrustedRead {
			readOnly = false
		}
	}
	switch {
	case supported == 0:
		return PermissionUnset
	case allAsk:
		return PermissionAlwaysAsk
	case readOnly:
		return PermissionReadOnly
	case allTrusted:
		return PermissionAll
	default:
		return PermissionCustom
	}
}

func (c connection) oauthStatus() string {
	if c.AuthMode != authOAuth {
		return ""
	}
	if len(c.OAuthGrantCipher) == 0 {
		return "needs_authorization"
	}
	return "authorized"
}

func (t tool) view() ToolView {
	return ToolView{
		ID: t.ID, Name: t.Name, Description: t.Description, Schema: t.Schema,
		Annotations: t.Annotations, Fingerprint: t.Fingerprint, Version: t.Version, Policy: t.Policy,
		UnsupportedReason: t.UnsupportedReason, TrustedReadAllowed: t.UnsupportedReason == "" && !t.BlocksTrustedRead,
	}
}

func (t tool) binding(c connection) ToolBinding {
	return ToolBinding{
		ConnectionID: c.ID, ConnectionVersion: c.Version, ToolID: t.ID, ToolVersion: t.Version,
		Fingerprint: t.Fingerprint, Name: t.Name, ConnectionName: c.Name, Endpoint: c.Endpoint,
		Description: t.Description, Schema: t.Schema, Policy: t.Policy,
	}
}
