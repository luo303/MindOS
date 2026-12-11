// Package config 读取并校验 MindOS 的启动配置。
package config

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	App       AppConfig
	Auth      AuthConfig
	Log       LogConfig
	DB        DBConfig
	AI        AIConfig
	Elastic   ElasticConfig
	Redis     RedisConfig
	Storage   StorageConfig
	Crypto    CryptoConfig
	Embedding EmbeddingConfig
	Rag       RagConfig
	Agent     AgentConfig
	MCP       MCPConfig
	OAuth     OAuthConfig
	Job       JobConfig
	Reaper    ReaperConfig
	Rabbit    RabbitConfig
}

type AppConfig struct {
	Env             string
	HTTPAddr        string
	ShutdownTimeout time.Duration
	// DataDir 相对进程的启动目录解析。
	DataDir string
}

type AuthConfig struct {
	SessionTTL time.Duration
	// RegistrationMode 只能是 open 或 closed，默认关闭。
	RegistrationMode string
	// AllowedOrigins 信任代理改写 Host 时的额外前端来源，允许协议、主机和端口。
	AllowedOrigins []string
	// RateLimitBackend 是登录、注册和 GitHub 登录的限流后端：memory | redis。
	// 默认 memory；多实例部署用 redis，Redis 不可用时运行时退回进程内限流。
	RateLimitBackend string
	// TrustedProxies 是可信反向代理的 IP/CIDR。只有来自这些地址的
	// X-Forwarded-For / X-Real-IP 会被采信；留空时直接使用连接地址。
	TrustedProxies []string
}

func (c AuthConfig) RegistrationOpen() bool { return c.RegistrationMode == "open" }

type LogConfig struct {
	Level  string
	Format string
}

type DBConfig struct {
	Host            string
	Port            int
	User            string
	Password        string
	Name            string
	SSLMode         string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	PingTimeout     time.Duration
	LogSQL          bool
}

// AIConfig 是 SQL 工具的独立只读账号，两项须同时设置，且账号不能与主库相同。
type AIConfig struct {
	DBUser     string
	DBPassword string
}

func (c AIConfig) Enabled() bool { return c.DBUser != "" }

type ElasticConfig struct {
	Backend      string
	URLs         []string
	Username     string
	Password     string
	IndexPrefix  string
	MemoryRecall bool
}

func (c ElasticConfig) Enabled() bool { return c.Backend == "es" }

func (c DBConfig) DSN() string {
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s TimeZone=UTC",
		c.Host, c.Port, c.User, c.Password, c.Name, c.SSLMode,
	)
}

type RedisConfig struct {
	Addr     string
	Password string
	DB       int
	PoolSize int
}

type StorageConfig struct {
	MaxUploadBytes int64
	MinIO          MinIOConfig
}

// MinIOConfig 的 Endpoint 使用 host:port，协议由 UseSSL 决定。
type MinIOConfig struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	Bucket    string
	UseSSL    bool
}

type CryptoConfig struct {
	// MasterKey 留空时在 DataDir 下生成并持久化。丢失密钥后无法解密原有配置。
	MasterKey string
}

type EmbeddingConfig struct {
	APIBase   string
	APIKey    string
	Model     string
	Timeout   time.Duration
	BatchSize int
}

func (c *Config) IsEmbeddingConfigured() bool {
	return c.Embedding.APIBase != "" && c.Embedding.APIKey != "" && c.Embedding.Model != ""
}

type RagConfig struct {
	TopK int
}

type AgentConfig struct {
	MaxSteps      int
	ContextWindow int64
	OutputReserve int64
	ContextMargin int64
}

type MCPConfig struct {
	Enabled bool
}

type OAuthConfig struct {
	Origin             string
	GitHubClientID     string
	GitHubClientSecret string
}

type JobConfig struct {
	Workers int
}

type ReaperConfig struct {
	Interval time.Duration
	// StaleAfter 应大于一次正常任务的处理耗时。
	StaleAfter time.Duration
	Retention  time.Duration
}

type RabbitConfig struct {
	Host     string
	Port     int
	User     string
	Password string
	VHost    string
	Queue    string
	Prefetch int
}

func (c RabbitConfig) URL() string {
	host := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	u := url.URL{
		Scheme: "amqp",
		User:   url.UserPassword(c.User, c.Password),
		Host:   host,
		Path:   "/" + strings.TrimPrefix(c.VHost, "/"),
	}
	return u.String()
}

func (c *Config) IsDev() bool { return c.App.Env == "dev" }

// Load 按进程环境变量、.env、默认值的顺序读取配置。
func Load() (*Config, error) {
	if err := loadDotEnv(".env"); err != nil {
		return nil, fmt.Errorf("load .env: %w", err)
	}

	reader := &envReader{}
	env := reader.text("APP_ENV", "dev")
	cfg := &Config{
		App: AppConfig{
			Env:             env,
			HTTPAddr:        reader.text("HTTP_ADDR", ":8080"),
			ShutdownTimeout: reader.duration("SHUTDOWN_TIMEOUT", 10*time.Second),
			DataDir:         reader.text("MINDOS_DATA_DIR", ".data"),
		},
		Auth: AuthConfig{
			SessionTTL:       reader.duration("AUTH_SESSION_TTL", 720*time.Hour),
			RegistrationMode: strings.ToLower(strings.TrimSpace(reader.text("AUTH_REGISTRATION", "closed"))),
			AllowedOrigins:   splitList(reader.text("AUTH_ALLOWED_ORIGINS", "")),
			RateLimitBackend: strings.ToLower(strings.TrimSpace(reader.text("AUTH_RATE_LIMIT_BACKEND", "memory"))),
			TrustedProxies:   splitList(reader.text("AUTH_TRUSTED_PROXIES", "")),
		},
		Log: LogConfig{
			Level:  strings.ToLower(reader.text("LOG_LEVEL", "debug")),
			Format: reader.text("LOG_FORMAT", "console"),
		},
		DB: DBConfig{
			Host:            reader.text("DB_HOST", "localhost"),
			Port:            reader.integer("DB_PORT", 5432),
			User:            reader.text("DB_USER", "mindos"),
			Password:        reader.text("DB_PASSWORD", ""),
			Name:            reader.text("DB_NAME", "mindos"),
			SSLMode:         reader.text("DB_SSLMODE", "disable"),
			MaxOpenConns:    reader.integer("DB_MAX_OPEN_CONNS", 25),
			MaxIdleConns:    reader.integer("DB_MAX_IDLE_CONNS", 10),
			ConnMaxLifetime: reader.duration("DB_CONN_MAX_LIFETIME", 30*time.Minute),
			PingTimeout:     reader.duration("DB_PING_TIMEOUT", 3*time.Second),
			LogSQL:          reader.boolean("DB_LOG_SQL", false),
		},
		AI: AIConfig{
			DBUser:     reader.text("AI_DB_USER", ""),
			DBPassword: reader.text("AI_DB_PASSWORD", ""),
		},
		Elastic: ElasticConfig{
			Backend:      strings.ToLower(reader.text("SEARCH_BACKEND", "native")),
			URLs:         splitList(reader.text("ELASTICSEARCH_URLS", "http://localhost:9200")),
			Username:     reader.text("ELASTICSEARCH_USERNAME", ""),
			Password:     reader.text("ELASTICSEARCH_PASSWORD", ""),
			IndexPrefix:  reader.text("ELASTICSEARCH_INDEX_PREFIX", "mindos"),
			MemoryRecall: reader.boolean("MEMORY_ES_RECALL_ENABLED", false),
		},
		Redis: RedisConfig{
			Addr:     reader.text("REDIS_ADDR", "localhost:6379"),
			Password: reader.text("REDIS_PASSWORD", ""),
			DB:       reader.integer("REDIS_DB", 0),
			PoolSize: reader.integer("REDIS_POOL_SIZE", 20),
		},
		Storage: StorageConfig{
			MaxUploadBytes: reader.integer64("STORAGE_MAX_UPLOAD_BYTES", 10<<20),
			MinIO: MinIOConfig{
				Endpoint:  reader.text("MINIO_ENDPOINT", "localhost:9000"),
				AccessKey: reader.text("MINIO_ACCESS_KEY", ""),
				SecretKey: reader.text("MINIO_SECRET_KEY", ""),
				Bucket:    reader.text("MINIO_BUCKET", "mindos"),
				UseSSL:    reader.boolean("MINIO_USE_SSL", false),
			},
		},
		Crypto: CryptoConfig{
			MasterKey: reader.text("MINDOS_MASTER_KEY", ""),
		},
		Rag: RagConfig{
			TopK: reader.integer("RAG_TOP_K", 8),
		},
		Embedding: EmbeddingConfig{
			APIBase:   strings.TrimRight(reader.text("EMBEDDING_API_BASE", ""), "/"),
			APIKey:    reader.text("EMBEDDING_API_KEY", ""),
			Model:     reader.text("EMBEDDING_MODEL", ""),
			Timeout:   reader.duration("EMBEDDING_TIMEOUT", 60*time.Second),
			BatchSize: reader.integer("EMBEDDING_BATCH_SIZE", 10),
		},
		Agent: AgentConfig{
			MaxSteps:      reader.integer("AGENT_MAX_STEPS", 30),
			ContextWindow: reader.integer64("AGENT_CONTEXT_WINDOW", 128000),
			OutputReserve: reader.integer64("AGENT_OUTPUT_RESERVE", 8192),
			ContextMargin: reader.integer64("AGENT_CONTEXT_MARGIN", 6400),
		},
		MCP: MCPConfig{
			Enabled: reader.boolean("MCP_ENABLED", false),
		},
		OAuth: OAuthConfig{
			Origin:             strings.TrimSuffix(reader.text("OAUTH_PUBLIC_ORIGIN", ""), "/"),
			GitHubClientID:     reader.text("AUTH_GITHUB_CLIENT_ID", ""),
			GitHubClientSecret: reader.text("AUTH_GITHUB_CLIENT_SECRET", ""),
		},
	}
	cfg.Job = JobConfig{
		Workers: reader.integer("JOB_WORKERS", 2),
	}
	cfg.Reaper = ReaperConfig{
		Interval:   reader.duration("REAPER_INTERVAL", 30*time.Second),
		StaleAfter: reader.duration("REAPER_STALE_AFTER", 2*time.Minute),
		Retention:  reader.duration("REAPER_RETENTION", 7*24*time.Hour),
	}
	cfg.Rabbit = RabbitConfig{
		Host:     reader.text("RABBITMQ_HOST", "localhost"),
		Port:     reader.integer("RABBITMQ_PORT", 5672),
		User:     reader.text("RABBITMQ_USER", "mindos"),
		Password: reader.text("RABBITMQ_PASSWORD", ""),
		VHost:    reader.text("RABBITMQ_VHOST", "/"),
		Queue:    reader.text("RABBITMQ_QUEUE", "mindos.jobs"),
		// 预取数与并发数一致：取多了只会在内存里堆着，停止时也更慢。
		Prefetch: reader.integer("RABBITMQ_PREFETCH", cfg.Job.Workers),
	}

	if err := reader.err(); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}
