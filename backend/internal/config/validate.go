package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

func (c *Config) validate() error {
	var errs []error
	switch c.App.Env {
	case "dev", "prod":
	default:
		errs = append(errs, fmt.Errorf("APP_ENV must be dev or prod, got %q", c.App.Env))
	}
	switch c.Log.Level {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error, got %q", c.Log.Level))
	}
	switch c.Log.Format {
	case "console", "json":
	default:
		errs = append(errs, fmt.Errorf("LOG_FORMAT must be console or json, got %q", c.Log.Format))
	}
	if c.App.ShutdownTimeout <= 0 {
		errs = append(errs, errors.New("SHUTDOWN_TIMEOUT must be greater than 0"))
	}
	if c.Auth.SessionTTL <= 0 {
		errs = append(errs, errors.New("AUTH_SESSION_TTL must be greater than 0"))
	}
	switch c.Auth.RegistrationMode {
	case "open", "closed":
	default:
		errs = append(errs, fmt.Errorf(
			"AUTH_REGISTRATION must be open or closed, got %q", c.Auth.RegistrationMode))
	}
	for _, origin := range c.Auth.AllowedOrigins {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			errs = append(errs, fmt.Errorf(
				"AUTH_ALLOWED_ORIGINS entry %q must look like http://localhost:5173", origin))
		}
	}
	switch c.Auth.RateLimitBackend {
	case "memory", "redis":
	default:
		errs = append(errs, fmt.Errorf(
			"AUTH_RATE_LIMIT_BACKEND must be memory or redis, got %q", c.Auth.RateLimitBackend))
	}
	if c.Auth.RateLimitBackend == "redis" {
		if strings.TrimSpace(c.Redis.Addr) == "" {
			errs = append(errs, errors.New("REDIS_ADDR is required when AUTH_RATE_LIMIT_BACKEND=redis"))
		}
		if c.Redis.DB < 0 {
			errs = append(errs, fmt.Errorf("REDIS_DB must not be negative, got %d", c.Redis.DB))
		}
		if c.Redis.PoolSize < 1 {
			errs = append(errs, fmt.Errorf("REDIS_POOL_SIZE must be greater than 0, got %d", c.Redis.PoolSize))
		}
	}
	for _, proxy := range c.Auth.TrustedProxies {
		if net.ParseIP(proxy) != nil {
			continue
		}
		if _, _, err := net.ParseCIDR(proxy); err != nil {
			errs = append(errs, fmt.Errorf(
				"AUTH_TRUSTED_PROXIES entry %q must be an IP or CIDR", proxy))
		}
	}
	if err := c.OAuth.validate(c.IsDev()); err != nil {
		errs = append(errs, err)
	}
	if c.DB.Host == "" {
		errs = append(errs, errors.New("DB_HOST is required"))
	}
	if c.DB.Port < 1 || c.DB.Port > 65535 {
		errs = append(errs, fmt.Errorf("DB_PORT must be between 1 and 65535, got %d", c.DB.Port))
	}
	if c.DB.Password == "" {
		errs = append(errs, errors.New("DB_PASSWORD is required"))
	}
	if c.DB.MaxOpenConns < 1 {
		errs = append(errs, fmt.Errorf("DB_MAX_OPEN_CONNS must be greater than 0, got %d", c.DB.MaxOpenConns))
	}
	if c.DB.MaxIdleConns < 0 {
		errs = append(errs, fmt.Errorf("DB_MAX_IDLE_CONNS must not be negative, got %d", c.DB.MaxIdleConns))
	}
	if c.DB.PingTimeout <= 0 {
		errs = append(errs, errors.New("DB_PING_TIMEOUT must be greater than 0"))
	}
	if c.Storage.MaxUploadBytes < 1 {
		errs = append(errs, fmt.Errorf(
			"STORAGE_MAX_UPLOAD_BYTES must be greater than 0, got %d", c.Storage.MaxUploadBytes))
	}
	if strings.TrimSpace(c.Storage.MinIO.Endpoint) == "" {
		errs = append(errs, errors.New("MINIO_ENDPOINT is required"))
	}
	if strings.Contains(c.Storage.MinIO.Endpoint, "://") {
		errs = append(errs, fmt.Errorf(
			"MINIO_ENDPOINT must be host:port without scheme, got %q", c.Storage.MinIO.Endpoint))
	}
	if c.Storage.MinIO.AccessKey == "" || c.Storage.MinIO.SecretKey == "" {
		errs = append(errs, errors.New("MINIO_ACCESS_KEY and MINIO_SECRET_KEY are required"))
	}
	if strings.TrimSpace(c.Storage.MinIO.Bucket) == "" {
		errs = append(errs, errors.New("MINIO_BUCKET is required"))
	}
	if err := c.Embedding.validateFields(); err != nil {
		errs = append(errs, err)
	}
	if c.Embedding.Timeout <= 0 {
		errs = append(errs, errors.New("EMBEDDING_TIMEOUT must be greater than 0"))
	}
	if c.Embedding.BatchSize < 1 || c.Embedding.BatchSize > 64 {
		errs = append(errs, fmt.Errorf(
			"EMBEDDING_BATCH_SIZE must be between 1 and 64, got %d", c.Embedding.BatchSize))
	}
	if (c.AI.DBUser == "") != (c.AI.DBPassword == "") {
		errs = append(errs, errors.New("AI_DB_USER and AI_DB_PASSWORD must be set together"))
	}
	if c.AI.Enabled() && c.AI.DBUser == c.DB.User {
		// 主库角色可能绕过 RLS。
		errs = append(errs, errors.New("AI_DB_USER must differ from DB_USER"))
	}
	switch c.Elastic.Backend {
	case "native", "es":
	default:
		errs = append(errs, fmt.Errorf("SEARCH_BACKEND must be native or es, got %q", c.Elastic.Backend))
	}
	if c.Elastic.Enabled() && len(c.Elastic.URLs) == 0 {
		errs = append(errs, errors.New("ELASTICSEARCH_URLS is required when SEARCH_BACKEND=es"))
	}
	if c.Elastic.MemoryRecall && !c.Elastic.Enabled() {
		errs = append(errs, errors.New("MEMORY_ES_RECALL_ENABLED requires SEARCH_BACKEND=es"))
	}
	if strings.TrimSpace(c.Elastic.IndexPrefix) == "" {
		errs = append(errs, errors.New("ELASTICSEARCH_INDEX_PREFIX must not be empty"))
	}
	if c.Rag.TopK < 1 || c.Rag.TopK > 20 {
		errs = append(errs, fmt.Errorf("RAG_TOP_K must be between 1 and 20, got %d", c.Rag.TopK))
	}
	if c.Agent.MaxSteps < 1 {
		errs = append(errs, fmt.Errorf("AGENT_MAX_STEPS must be at least 1, got %d", c.Agent.MaxSteps))
	}
	if c.Agent.ContextWindow < 1 || c.Agent.ContextWindow > 2147483647 {
		errs = append(errs, errors.New("AGENT_CONTEXT_WINDOW must be a positive 32-bit integer"))
	}
	if c.Agent.OutputReserve < 0 || c.Agent.OutputReserve >= c.Agent.ContextWindow {
		errs = append(errs, errors.New("AGENT_OUTPUT_RESERVE must be nonnegative and smaller than AGENT_CONTEXT_WINDOW"))
	}
	if c.Agent.ContextMargin < 0 || c.Agent.ContextMargin >= c.Agent.ContextWindow ||
		(c.Agent.OutputReserve >= 0 && c.Agent.OutputReserve < c.Agent.ContextWindow &&
			c.Agent.ContextMargin >= c.Agent.ContextWindow-c.Agent.OutputReserve) {
		errs = append(errs, errors.New("AGENT_CONTEXT_MARGIN and AGENT_OUTPUT_RESERVE must leave room in AGENT_CONTEXT_WINDOW"))
	}
	if c.Job.Workers < 1 || c.Job.Workers > 64 {
		errs = append(errs, fmt.Errorf("JOB_WORKERS must be between 1 and 64, got %d", c.Job.Workers))
	}
	if c.Reaper.Interval <= 0 {
		errs = append(errs, errors.New("REAPER_INTERVAL must be greater than 0"))
	}
	if c.Reaper.StaleAfter < 30*time.Second {
		errs = append(errs, fmt.Errorf("REAPER_STALE_AFTER must be at least 30s, got %s", c.Reaper.StaleAfter))
	}
	if c.Reaper.Retention < time.Hour {
		errs = append(errs, fmt.Errorf("REAPER_RETENTION must be at least 1h, got %s", c.Reaper.Retention))
	}
	if strings.TrimSpace(c.Rabbit.Host) == "" {
		errs = append(errs, errors.New("RABBITMQ_HOST is required"))
	}
	if c.Rabbit.Port < 1 || c.Rabbit.Port > 65535 {
		errs = append(errs, fmt.Errorf("RABBITMQ_PORT must be between 1 and 65535, got %d", c.Rabbit.Port))
	}
	if c.Rabbit.User == "" || c.Rabbit.Password == "" {
		errs = append(errs, errors.New("RABBITMQ_USER and RABBITMQ_PASSWORD are required"))
	}
	if strings.TrimSpace(c.Rabbit.Queue) == "" {
		errs = append(errs, errors.New("RABBITMQ_QUEUE is required"))
	}
	if c.Rabbit.Prefetch < 1 || c.Rabbit.Prefetch > 256 {
		errs = append(errs, fmt.Errorf("RABBITMQ_PREFETCH must be between 1 and 256, got %d", c.Rabbit.Prefetch))
	}
	return errors.Join(errs...)
}

func (c OAuthConfig) validate(dev bool) error {
	if c.Origin != "" {
		origin, err := oauthURL(c.Origin)
		if err != nil || origin.Path != "" || (origin.Scheme != "https" &&
			!(dev && origin.Scheme == "http" && isLoopbackHost(origin.Hostname()))) {
			return errors.New("OAUTH_PUBLIC_ORIGIN must be an HTTPS origin or an HTTP loopback origin in development")
		}
	}
	if c.GitHubClientID == "" && c.GitHubClientSecret == "" {
		return nil
	}
	if c.Origin == "" {
		return errors.New("OAUTH_PUBLIC_ORIGIN is required for GitHub login")
	}
	if c.GitHubClientID == "" || c.GitHubClientSecret == "" {
		return errors.New("AUTH_GITHUB_CLIENT_ID and AUTH_GITHUB_CLIENT_SECRET must be set together")
	}
	return nil
}

func oauthURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#") {
		return nil, errors.New("invalid OAuth URL")
	}
	return u, nil
}

func isLoopbackHost(host string) bool {
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1"
}

func (c EmbeddingConfig) validateFields() error {
	fields := [...]struct{ name, value string }{
		{"EMBEDDING_API_BASE", c.APIBase},
		{"EMBEDDING_API_KEY", c.APIKey},
		{"EMBEDDING_MODEL", c.Model},
	}
	var missing []string
	for _, field := range fields {
		if field.value == "" {
			missing = append(missing, field.name)
		}
	}
	if len(missing) == 0 || len(missing) == len(fields) {
		return nil
	}
	return fmt.Errorf("EMBEDDING model config must be all set or all empty, missing: %s", strings.Join(missing, ", "))
}
