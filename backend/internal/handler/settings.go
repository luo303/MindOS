package handler

import (
	"context"
	"fmt"

	"github.com/gin-gonic/gin"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/config"
	"github.com/luo303/mindos/backend/internal/httpx"
)

// EmbeddingProbe 是一次向量模型连通性测试的结果。
type EmbeddingProbe struct {
	Model      string
	Dimensions int
	LatencyMS  int64
}

// EmbeddingProbeFunc 由 cmd/server 注入：真发一条短文本给模型。
//
// 为 nil 表示未配置向量模型。这里不让 handler 直接持有模型客户端：
// handler 只负责 HTTP 形状，能力从外面传进来，测试里塞一个假函数就够了。
type EmbeddingProbeFunc func(ctx context.Context) (EmbeddingProbe, error)

// SettingsHandler 提供只读的配置视图（GET /settings）与模型连通性测试。
//
// 安全边界：这个接口面向"本地单用户"也不返回完整密钥——
// 浏览器、终端历史、日志抓取都有可能把响应内容带出去。
// 只输出"是否已配置 + 脱敏片段"，足够人确认"配的是不是那把 Key"。
type SettingsHandler struct {
	cfg   *config.Config
	probe EmbeddingProbeFunc
}

// NewSettingsHandler 创建设置视图 handler。持有的是只读配置指针，
// handler 不提供任何写接口，修改配置只能改 .env 后重启。
//
// probe 为 nil 时，测试接口返回 MODEL_NOT_CONFIGURED 而不是 500：
// "没配"是已知状态，不是故障。
func NewSettingsHandler(cfg *config.Config, probe EmbeddingProbeFunc) *SettingsHandler {
	return &SettingsHandler{cfg: cfg, probe: probe}
}

// embeddingTestView 是连通性测试的响应体。
type embeddingTestView struct {
	OK         bool   `json:"ok"`
	Model      string `json:"model"`
	Dimensions int    `json:"dimensions"`
	LatencyMS  int64  `json:"latency_ms"`
}

// TestEmbedding 真调一次向量模型：POST /settings/embedding/test。
//
// 为什么不复用 /system/status：状态接口要快、可频繁轮询，不能每次都打外部模型。
// 而这个接口的唯一目的就是"配的到底能不能用"，不真调用等于没测。
func (h *SettingsHandler) TestEmbedding(c *gin.Context) {
	if h.probe == nil {
		httpx.Fail(c, httpx.ErrModelNotConfigured.WithMessage(
			"embedding model is not configured; set EMBEDDING_API_BASE, EMBEDDING_API_KEY and EMBEDDING_MODEL"))
		return
	}
	res, err := h.probe(c.Request.Context())
	if err != nil {
		// 原始错误里可能带厂商返回的 status 与短提示（我们截过 300 字节），
		// 它不包含 Key，直接给调用方看比"upstream failed"有用得多。
		httpx.Fail(c, httpx.ErrUpstreamFailed.WithMessage("%s", err.Error()))
		return
	}
	httpx.OK(c, embeddingTestView{
		OK:         true,
		Model:      res.Model,
		Dimensions: res.Dimensions,
		LatencyMS:  res.LatencyMS,
	})
}

// modelSettingsView 是单个模型配置的对外视图。
type modelSettingsView struct {
	APIBase          string `json:"api_base"`
	Model            string `json:"model"`
	APIKeyMasked     string `json:"api_key_masked"` // 空串表示未配置
	APIKeyConfigured bool   `json:"api_key_configured"`
}

// settingsView 是 /settings 的响应体。字段与 config.Config 一一对应，
// 但只包含"可以给用户看"的子集——密码字段一律不出现，密钥只给脱敏值。
type settingsView struct {
	App struct {
		Env      string `json:"env"`
		HTTPAddr string `json:"http_addr"`
	} `json:"app"`
	Log struct {
		Level  string `json:"level"`
		Format string `json:"format"`
	} `json:"log"`
	DB struct {
		Host    string `json:"host"`
		Port    int    `json:"port"`
		Name    string `json:"name"`
		SSLMode string `json:"sslmode"`
		User    string `json:"user"`
	} `json:"db"`
	Redis struct {
		Addr               string `json:"addr"`
		DB                 int    `json:"db"`
		PoolSize           int    `json:"pool_size"`
		PasswordConfigured bool   `json:"password_configured"`
	} `json:"redis"`
	// 存储只有 MinIO 一种后端，所以这里没有 driver/dir 字段——
	// 暴露一个永远等于 minio 的字段，只会让人以为它可以改。
	Storage struct {
		Endpoint       string `json:"endpoint"`
		Bucket         string `json:"bucket"`
		MaxUploadBytes int64  `json:"max_upload_bytes"`
	} `json:"storage"`
	// 对话模型不在这里：它由用户配置并落库（/chat-models），
	// 环境变量里已经没有这一组配置了。这里返回一个空对象只会让人以为
	// "配了但读不到"，不如干脆不出现。
	Embedding modelSettingsView `json:"embedding"`
	Agent     struct {
		MaxSteps      int   `json:"max_steps"`
		MaxToolCalls  int   `json:"max_tool_calls"`
		ContextWindow int64 `json:"context_window"`
		OutputReserve int64 `json:"output_reserve"`
		ContextMargin int64 `json:"context_margin"`
	} `json:"agent"`
}

// Get 返回当前配置视图。
func (h *SettingsHandler) Get(c *gin.Context) {
	cfg := h.cfg
	view := settingsView{}

	view.App.Env = cfg.App.Env
	view.App.HTTPAddr = cfg.App.HTTPAddr
	view.Log.Level = cfg.Log.Level
	view.Log.Format = cfg.Log.Format
	view.DB.Host = cfg.DB.Host
	view.DB.Port = cfg.DB.Port
	view.DB.Name = cfg.DB.Name
	view.DB.SSLMode = cfg.DB.SSLMode
	view.DB.User = cfg.DB.User
	view.Redis.Addr = cfg.Redis.Addr
	view.Redis.DB = cfg.Redis.DB
	view.Redis.PoolSize = cfg.Redis.PoolSize
	view.Redis.PasswordConfigured = cfg.Redis.Password != ""
	view.Storage.Endpoint = cfg.Storage.MinIO.Endpoint
	view.Storage.Bucket = cfg.Storage.MinIO.Bucket
	view.Storage.MaxUploadBytes = cfg.Storage.MaxUploadBytes
	view.Embedding = modelView(cfg.Embedding.APIBase, cfg.Embedding.APIKey, cfg.Embedding.Model)
	view.Agent.MaxSteps = cfg.Agent.MaxSteps
	view.Agent.MaxToolCalls = agent.MaxToolCalls
	view.Agent.ContextWindow = cfg.Agent.ContextWindow
	view.Agent.OutputReserve = cfg.Agent.OutputReserve
	view.Agent.ContextMargin = cfg.Agent.ContextMargin

	httpx.OK(c, view)
}

func modelView(apiBase, apiKey, model string) modelSettingsView {
	return modelSettingsView{
		APIBase:          apiBase,
		Model:            model,
		APIKeyMasked:     maskSecret(apiKey),
		APIKeyConfigured: apiKey != "",
	}
}

// maskSecret 把密钥脱敏成"前 4 位 **** 后 4 位"。
//
// 长度不足 9 的密钥信息量本来就低，直接全遮；
// 返回值永远不包含原始完整内容，调用方无法"忘了遮"。
func maskSecret(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "****"
	}
	return fmt.Sprintf("%s****%s", s[:4], s[len(s)-4:])
}
