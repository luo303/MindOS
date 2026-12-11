package config

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// setRequiredEnv 填入"不配就起不来"的必填项，让用例只关心自己要验证的那部分。
// 目前必填的有两类：数据库密码、MinIO 凭据（原文存储唯一后端）。
func setRequiredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DB_PASSWORD", "test-password")
	t.Setenv("MINIO_ACCESS_KEY", "mindos")
	t.Setenv("MINIO_SECRET_KEY", "test-secret")
	t.Setenv("RABBITMQ_PASSWORD", "test-password")
	// 不设 MINIO_BUCKET：它的默认值 mindos 本身就非空，能满足必填校验，
	// 留给用例自己断言默认值。
}

func TestMCPEnabledIsOptIn(t *testing.T) {
	t.Chdir(t.TempDir())
	setRequiredEnv(t)
	t.Setenv("MCP_ENABLED", "")
	cfg, err := Load()
	if err != nil || cfg.MCP.Enabled {
		t.Fatalf("default Load = %v, err = %v", cfg, err)
	}
	t.Setenv("MCP_ENABLED", "true")
	cfg, err = Load()
	if err != nil || !cfg.MCP.Enabled {
		t.Fatalf("enabled Load = %v, err = %v", cfg, err)
	}
}

// TestLoadRejectsInvalidTypedConfig 直接守住启动路径：多个配置同时写错时一次报全。
func TestLoadRejectsInvalidTypedConfig(t *testing.T) {
	t.Chdir(t.TempDir()) // 不读取仓库里的 .env，让测试只受显式环境变量影响
	setRequiredEnv(t)
	t.Setenv("DB_PORT", "not-a-number")
	t.Setenv("SHUTDOWN_TIMEOUT", "10")
	t.Setenv("DB_LOG_SQL", "maybe")

	_, err := Load()
	if err == nil {
		t.Fatal("expected Load to reject invalid typed config")
	}
	for _, key := range []string{"DB_PORT", "SHUTDOWN_TIMEOUT", "DB_LOG_SQL"} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("error %q does not include %s", err, key)
		}
	}
}

// TestLoadReadsValidTypedConfig 确认严格解析没有误伤合法值。
func TestLoadReadsValidTypedConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	setRequiredEnv(t)
	t.Setenv("DB_PORT", "6543")
	t.Setenv("DB_MAX_OPEN_CONNS", "12")
	t.Setenv("DB_MAX_IDLE_CONNS", "4")
	t.Setenv("SHUTDOWN_TIMEOUT", "5s")
	t.Setenv("DB_PING_TIMEOUT", "500ms")
	t.Setenv("DB_LOG_SQL", "false")
	t.Setenv("LOG_LEVEL", "INFO")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DB.Port != 6543 {
		t.Fatalf("DB.Port = %d, want 6543", cfg.DB.Port)
	}
	if cfg.DB.MaxOpenConns != 12 || cfg.DB.MaxIdleConns != 4 {
		t.Fatalf("pool = (%d, %d), want (12, 4)", cfg.DB.MaxOpenConns, cfg.DB.MaxIdleConns)
	}
	if cfg.App.ShutdownTimeout != 5*time.Second {
		t.Fatalf("ShutdownTimeout = %v, want 5s", cfg.App.ShutdownTimeout)
	}
	if cfg.DB.PingTimeout != 500*time.Millisecond {
		t.Fatalf("PingTimeout = %v, want 500ms", cfg.DB.PingTimeout)
	}
	if cfg.DB.LogSQL {
		t.Fatal("DB.LogSQL = true, want false")
	}
	if cfg.Log.Level != "info" {
		t.Fatalf("Log.Level = %q, want normalized info", cfg.Log.Level)
	}
}

// TestLoadUsesDefaultsForBlankValues 确认空字符串仍按"未配置"处理，不误伤本地默认配置。
func TestLoadUsesDefaultsForBlankValues(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("APP_ENV", "")
	t.Setenv("DB_PORT", "")
	t.Setenv("DB_MAX_OPEN_CONNS", "")
	t.Setenv("SHUTDOWN_TIMEOUT", "")
	t.Setenv("DB_LOG_SQL", "")
	setRequiredEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.App.ShutdownTimeout != 10*time.Second {
		t.Fatalf("ShutdownTimeout = %v, want 10s", cfg.App.ShutdownTimeout)
	}
	if cfg.DB.Port != 5432 {
		t.Fatalf("DB.Port = %d, want 5432", cfg.DB.Port)
	}
	if cfg.DB.MaxOpenConns != 25 {
		t.Fatalf("MaxOpenConns = %d, want 25", cfg.DB.MaxOpenConns)
	}
	if cfg.DB.LogSQL {
		t.Fatal("DB.LogSQL = true, want default false")
	}
}

// TestLoadNewPhase2Defaults 确认 Phase 2 新增配置的默认值与"全空即未配置"语义。
func TestLoadNewPhase2Defaults(t *testing.T) {
	t.Chdir(t.TempDir())
	setRequiredEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Storage.MinIO.Endpoint != "localhost:9000" || cfg.Storage.MinIO.Bucket != "mindos" {
		t.Fatalf("Storage.MinIO = %+v, want localhost:9000/mindos", cfg.Storage.MinIO)
	}
	if cfg.Embedding.APIBase != "" || cfg.Embedding.APIKey != "" || cfg.Embedding.Model != "" {
		t.Fatalf("Embedding should be empty by default, got %+v", cfg.Embedding)
	}
	if cfg.Agent.MaxSteps != 30 || cfg.Agent.ContextWindow != 128000 || cfg.Agent.OutputReserve != 8192 || cfg.Agent.ContextMargin != 6400 {
		t.Fatalf("Agent defaults wrong: %+v", cfg.Agent)
	}
}

// TestLoadReadsModelAndBudgetConfig 确认模型与预算配置按填写值生效。
func TestLoadReadsModelAndBudgetConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	setRequiredEnv(t)
	// MinIO 是唯一存储后端，凭据属于必填项，这里给够最小可用配置。
	t.Setenv("MINIO_ACCESS_KEY", "mindos")
	t.Setenv("MINIO_SECRET_KEY", "test-secret")
	t.Setenv("MINIO_BUCKET", "mindos-test")
	t.Setenv("EMBEDDING_API_BASE", "https://api.example.com/v1/")
	t.Setenv("EMBEDDING_API_KEY", "sk-1234567890abcdef")
	t.Setenv("EMBEDDING_MODEL", "bge-m3")
	t.Setenv("AGENT_MAX_STEPS", "15")
	t.Setenv("AGENT_TOKEN_BUDGET", "ignored")
	t.Setenv("AGENT_CONTEXT_WINDOW", "64000")
	t.Setenv("AGENT_OUTPUT_RESERVE", "4096")
	t.Setenv("AGENT_CONTEXT_MARGIN", "3200")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// 结尾斜杠被归一化掉，避免拼 URL 时出现双斜杠。
	if cfg.Embedding.APIBase != "https://api.example.com/v1" {
		t.Fatalf("Embedding.APIBase = %q, want trailing slash trimmed", cfg.Embedding.APIBase)
	}
	if !cfg.IsEmbeddingConfigured() {
		t.Fatal("Embedding should be configured when all three fields are set")
	}
	if cfg.Storage.MinIO.Bucket != "mindos-test" {
		t.Fatalf("Storage.MinIO.Bucket = %q", cfg.Storage.MinIO.Bucket)
	}
	if cfg.Agent.MaxSteps != 15 || cfg.Agent.ContextWindow != 64000 || cfg.Agent.OutputReserve != 4096 || cfg.Agent.ContextMargin != 3200 {
		t.Fatalf("Agent = %+v", cfg.Agent)
	}
}

// TestLoadRejectsPartialEmbeddingConfig 确认向量模型配置只配一半时启动报错并指出缺哪几项。
//
// 对话模型已不在这里：它由用户配置并存库，服务端不再读 LLM_* 环境变量。
// 可信来源必须是 Origin 的形态；写错了会让合法请求被 CSRF 校验静默拒绝，
// 所以宁可启动失败。
func TestLoadAllowedOrigins(t *testing.T) {
	t.Chdir(t.TempDir())
	setRequiredEnv(t)

	t.Setenv("AUTH_ALLOWED_ORIGINS", "http://localhost:5173, https://app.example.com")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []string{"http://localhost:5173", "https://app.example.com"}
	if len(cfg.Auth.AllowedOrigins) != len(want) {
		t.Fatalf("allowed origins = %v, want %v", cfg.Auth.AllowedOrigins, want)
	}
	for i := range want {
		if cfg.Auth.AllowedOrigins[i] != want[i] {
			t.Errorf("origin[%d] = %q, want %q", i, cfg.Auth.AllowedOrigins[i], want[i])
		}
	}

	// 带路径的写法是常见的误解：Origin 头里没有路径。
	t.Setenv("AUTH_ALLOWED_ORIGINS", "http://localhost:5173/app")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "AUTH_ALLOWED_ORIGINS") {
		t.Fatalf("err = %v, want AUTH_ALLOWED_ORIGINS validation error", err)
	}

	// 空值表示"只接受同源"，不是错误。
	t.Setenv("AUTH_ALLOWED_ORIGINS", "")
	if cfg, err := Load(); err != nil || len(cfg.Auth.AllowedOrigins) != 0 {
		t.Fatalf("blank value: cfg=%+v err=%v", cfg.Auth.AllowedOrigins, err)
	}
}

func TestLoadReadsRateLimitBackendAndTrustedProxies(t *testing.T) {
	t.Chdir(t.TempDir())
	setRequiredEnv(t)
	t.Setenv("AUTH_RATE_LIMIT_BACKEND", "REDIS")
	t.Setenv("AUTH_TRUSTED_PROXIES", "127.0.0.1, 10.0.0.0/8")
	t.Setenv("REDIS_ADDR", "redis:6379")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Auth.RateLimitBackend != "redis" {
		t.Fatalf("RateLimitBackend = %q, want redis", cfg.Auth.RateLimitBackend)
	}
	if len(cfg.Auth.TrustedProxies) != 2 ||
		cfg.Auth.TrustedProxies[0] != "127.0.0.1" || cfg.Auth.TrustedProxies[1] != "10.0.0.0/8" {
		t.Fatalf("TrustedProxies = %v", cfg.Auth.TrustedProxies)
	}

	// 空白表示默认内存限流，不是错误。
	t.Setenv("AUTH_RATE_LIMIT_BACKEND", "")
	cfg, err = Load()
	if err != nil || cfg.Auth.RateLimitBackend != "memory" {
		t.Fatalf("default backend = %q, err = %v", cfg.Auth.RateLimitBackend, err)
	}

	// 非法代理地址必须阻止启动，错误信息要能直接定位配置项。
	t.Setenv("AUTH_TRUSTED_PROXIES", "127.0.0.1,not-a-proxy")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "AUTH_TRUSTED_PROXIES") {
		t.Fatalf("err = %v, want AUTH_TRUSTED_PROXIES validation error", err)
	}
}

func TestLoadRejectsPartialEmbeddingConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	setRequiredEnv(t)
	t.Setenv("EMBEDDING_API_KEY", "sk-only-key")

	_, err := Load()
	if err == nil {
		t.Fatal("expected Load to reject partial embedding config")
	}
	for _, key := range []string{"EMBEDDING_API_BASE", "EMBEDDING_MODEL"} {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("error %q does not include missing key %s", err, key)
		}
	}
}

// TestValidate 覆盖必然阻止服务启动的语义错误。
func TestValidate(t *testing.T) {
	valid := func() *Config {
		return &Config{
			App:  AppConfig{Env: "dev", ShutdownTimeout: 10 * time.Second},
			Auth: AuthConfig{RateLimitBackend: "memory"},
			Log:  LogConfig{Level: "debug", Format: "console"},
			DB: DBConfig{
				Host:         "localhost",
				Port:         5432,
				Password:     "pw",
				MaxOpenConns: 25,
				MaxIdleConns: 10,
				PingTimeout:  3 * time.Second,
			},
			// MinIO 是唯一存储后端，这一组用例关心的是各字段自身的校验，
			// 存储项的必填校验由下面三条 minio 用例单独覆盖。
			Storage: StorageConfig{
				MaxUploadBytes: 10 << 20,
				MinIO: MinIOConfig{
					Endpoint:  "localhost:9000",
					AccessKey: "key",
					SecretKey: "secret",
					Bucket:    "mindos",
				},
			},
		}
	}

	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{name: "app env", mutate: func(c *Config) { c.App.Env = "staging" }, want: "APP_ENV"},
		{name: "log level", mutate: func(c *Config) { c.Log.Level = "verbose" }, want: "LOG_LEVEL"},
		{name: "log format", mutate: func(c *Config) { c.Log.Format = "text" }, want: "LOG_FORMAT"},
		{name: "rate limit backend", mutate: func(c *Config) { c.Auth.RateLimitBackend = "memcached" }, want: "AUTH_RATE_LIMIT_BACKEND"},
		{name: "trusted proxy", mutate: func(c *Config) { c.Auth.TrustedProxies = []string{"not-an-ip"} }, want: "AUTH_TRUSTED_PROXIES"},
		{name: "redis address", mutate: func(c *Config) {
			c.Auth.RateLimitBackend = "redis"
			c.Redis.Addr = " "
		}, want: "REDIS_ADDR"},
		{name: "redis db", mutate: func(c *Config) {
			c.Auth.RateLimitBackend = "redis"
			c.Redis.Addr = "localhost:6379"
			c.Redis.DB = -1
		}, want: "REDIS_DB"},
		{name: "redis pool size", mutate: func(c *Config) {
			c.Auth.RateLimitBackend = "redis"
			c.Redis.Addr = "localhost:6379"
			c.Redis.PoolSize = 0
		}, want: "REDIS_POOL_SIZE"},
		{name: "memory ES recall with native backend", mutate: func(c *Config) { c.Elastic.MemoryRecall = true }, want: "MEMORY_ES_RECALL_ENABLED requires SEARCH_BACKEND=es"},
		{name: "shutdown timeout", mutate: func(c *Config) { c.App.ShutdownTimeout = 0 }, want: "SHUTDOWN_TIMEOUT"},
		{name: "db host", mutate: func(c *Config) { c.DB.Host = "" }, want: "DB_HOST"},
		{name: "db port", mutate: func(c *Config) { c.DB.Port = 70000 }, want: "DB_PORT"},
		{name: "db password", mutate: func(c *Config) { c.DB.Password = "" }, want: "DB_PASSWORD"},
		{name: "max open conns", mutate: func(c *Config) { c.DB.MaxOpenConns = 0 }, want: "DB_MAX_OPEN_CONNS"},
		{name: "max idle conns", mutate: func(c *Config) { c.DB.MaxIdleConns = -1 }, want: "DB_MAX_IDLE_CONNS"},
		{name: "ping timeout", mutate: func(c *Config) { c.DB.PingTimeout = 0 }, want: "DB_PING_TIMEOUT"},
		{name: "minio endpoint empty", mutate: func(c *Config) { c.Storage.MinIO.Endpoint = " " }, want: "MINIO_ENDPOINT"},
		{name: "minio endpoint with scheme", mutate: func(c *Config) {
			c.Storage.MinIO.Endpoint = "http://localhost:9000"
		}, want: "MINIO_ENDPOINT"},
		{name: "minio credentials missing", mutate: func(c *Config) {
			c.Storage.MinIO.AccessKey = ""
		}, want: "MINIO_ACCESS_KEY"},
		{name: "minio bucket missing", mutate: func(c *Config) {
			c.Storage.MinIO.Bucket = " "
		}, want: "MINIO_BUCKET"},
		{name: "agent max steps", mutate: func(c *Config) { c.Agent.MaxSteps = 0 }, want: "AGENT_MAX_STEPS"},
		{name: "agent context window", mutate: func(c *Config) { c.Agent.ContextWindow = 0 }, want: "AGENT_CONTEXT_WINDOW"},
		{name: "agent output reserve", mutate: func(c *Config) { c.Agent.OutputReserve = -1 }, want: "AGENT_OUTPUT_RESERVE"},
		{name: "agent context margin", mutate: func(c *Config) { c.Agent.ContextMargin = c.Agent.ContextWindow - c.Agent.OutputReserve }, want: "AGENT_CONTEXT_MARGIN"},
		{name: "embedding partial", mutate: func(c *Config) {
			c.Embedding.APIBase = "https://x"
			c.Embedding.APIKey = "k"
		}, want: "EMBEDDING_MODEL"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid()
			tc.mutate(cfg)
			err := cfg.validate()
			if err == nil {
				t.Fatal("expected validation error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not include %s", err, tc.want)
			}
		})
	}
}

// 密码里带 @ : / 这类字符时，拼字符串会得到一个连不上的地址。
// 用 net/url 组装后必须能原样解回来。
func TestRabbitConfigURLRoundTrip(t *testing.T) {
	cfg := RabbitConfig{
		Host: "localhost", Port: 5672,
		User: "mindos", Password: "p@ss:word/x",
		VHost: "/", Queue: "mindos.jobs",
	}

	u, err := url.Parse(cfg.URL())
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	if u.Scheme != "amqp" || u.Host != "localhost:5672" || u.Path != "/" {
		t.Errorf("address = %s://%s%s", u.Scheme, u.Host, u.Path)
	}
	if u.User.Username() != "mindos" {
		t.Errorf("user = %q", u.User.Username())
	}
	if pw, _ := u.User.Password(); pw != "p@ss:word/x" {
		t.Errorf("password round trip = %q", pw)
	}

	// 非根 vhost 要落到 path 上，否则会连到默认 vhost 而不是配置的那个。
	cfg.VHost = "mindos"
	if u, _ := url.Parse(cfg.URL()); u.Path != "/mindos" {
		t.Errorf("vhost path = %q, want /mindos", u.Path)
	}
}

func TestOAuthRequiresTrustedCallbackOrigin(t *testing.T) {
	t.Chdir(t.TempDir())
	setRequiredEnv(t)
	t.Setenv("AUTH_GITHUB_CLIENT_ID", "test-client")
	t.Setenv("AUTH_GITHUB_CLIENT_SECRET", "fixture-secret")
	for _, origin := range []string{"", "https://mindos.example/settings", "http://mindos.example", "https://mindos.example?next=/"} {
		t.Setenv("OAUTH_PUBLIC_ORIGIN", origin)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "OAUTH_PUBLIC_ORIGIN") {
			t.Errorf("accepted invalid OAuth origin %q: %v", origin, err)
		}
	}
	t.Setenv("OAUTH_PUBLIC_ORIGIN", "https://mindos.example/")
	cfg, err := Load()
	if err != nil || cfg.OAuth.Origin != "https://mindos.example" || cfg.OAuth.GitHubClientID != "test-client" {
		t.Fatalf("failed to load OAuth configuration: %v", err)
	}
}
