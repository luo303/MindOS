// MindOS 服务入口，负责启动顺序和进程级资源清理。
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"go.uber.org/zap"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/auth"
	"github.com/luo303/mindos/backend/internal/chat"
	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/config"
	"github.com/luo303/mindos/backend/internal/handler"
	"github.com/luo303/mindos/backend/internal/knowledge"
	"github.com/luo303/mindos/backend/internal/logging"
	"github.com/luo303/mindos/backend/internal/mcp"
	"github.com/luo303/mindos/backend/internal/memory"
	"github.com/luo303/mindos/backend/internal/platform"
	platformmcp "github.com/luo303/mindos/backend/internal/platform/mcp"
	"github.com/luo303/mindos/backend/internal/platform/oauth"
	"github.com/luo303/mindos/backend/internal/router"
	"github.com/luo303/mindos/backend/internal/stats"
	"github.com/luo303/mindos/backend/internal/task"
	"github.com/luo303/mindos/backend/internal/todo"
)

// version 可以在编译时注入：go build -ldflags "-X main.version=v0.1.0"
var version = "dev"

func main() {
	// run 返回 error，main 只负责打印和退出码。
	// 这样所有资源清理都能用 defer 完成，而不需要在多处 os.Exit（os.Exit 不会执行 defer）。
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "mindos: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	log, err := logging.New(cfg.Log)
	if err != nil {
		return fmt.Errorf("init logger: %w", err)
	}
	defer func() { _ = log.Sync() }()

	log.Info("starting mindos",
		zap.String("version", version),
		zap.String("env", cfg.App.Env),
		zap.String("addr", cfg.App.HTTPAddr),
	)

	// 收到 SIGINT 或 SIGTERM 时取消进程的根 context。
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := platform.NewPostgres(ctx, cfg.DB, log)
	if err != nil {
		return err // NewPostgres 已经描述了是哪个环节失败
	}
	defer func() {
		if err := platform.ClosePostgres(db); err != nil {
			log.Warn("close postgres", zap.Error(err))
		}
	}()

	// 配置了 AI_DB_USER 时，为知识 SQL 查询建立独立的只读连接池并检查角色权限。
	var sqlExecutor *agent.SQLExecutor
	if cfg.AI.Enabled() {
		aiPool, err := platform.NewReadOnlyPool(ctx, cfg.DB, cfg.AI.DBUser, cfg.AI.DBPassword)
		if err != nil {
			return err
		}
		defer func() { _ = aiPool.Close() }()

		if err := agent.CheckAIReader(ctx, aiPool); err != nil {
			return err
		}
		sqlExecutor = agent.NewSQLExecutor(aiPool)
		log.Info("sql query tool enabled", zap.String("db_user", cfg.AI.DBUser))
	} else {
		log.Info("sql query tool disabled: AI_DB_USER not set")
	}

	indexes, err := newSearchIndexes(ctx, cfg.Elastic, db, log)
	if err != nil {
		return err
	}

	health := handler.NewHealthHandler(db, cfg.DB.PingTimeout, version)
	migrationRunner, err := checkDatabaseSchema(ctx, db, log, cfg.MCP.Enabled || cfg.OAuth.GitHubClientID != "")
	if err != nil {
		return err
	}

	// 启动时验证 MinIO 连接和 bucket，及早发现部署配置错误。
	store, err := platform.NewMinIOStore(ctx, cfg.Storage.MinIO)
	if err != nil {
		return err
	}
	log.Info("document storage ready",
		zap.String("endpoint", store.Endpoint()),
		zap.String("bucket", store.Bucket()),
	)

	rabbit := platform.NewRabbitManager(platform.RabbitOptions{
		URL:      cfg.Rabbit.URL(),
		Queue:    cfg.Rabbit.Queue,
		Prefetch: cfg.Rabbit.Prefetch,
	}, log.Named("rabbit"))

	embedder, err := newEmbedder(ctx, cfg, db, log)
	if err != nil {
		return err
	}
	var embedding knowledge.Embedder
	if embedder != nil {
		embedding = embedder // 未配置时保留 nil 接口，避免装入 nil 指针。
	}

	system := newSystemHandler(db, cfg.DB.PingTimeout, migrationRunner, store)
	settings := handler.NewSettingsHandler(cfg, embeddingProbe(embedder))

	authRepo := auth.NewRepository(db)
	authSvc := auth.NewService(authRepo, cfg.Auth.SessionTTL, cfg.Auth.RegistrationOpen(), log.Named("auth"))

	rateLimiters := auth.NewMemoryLimiters()
	if cfg.Auth.RateLimitBackend == "redis" {
		redisClient := platform.NewRedis(cfg.Redis)
		defer func() {
			if err := platform.CloseRedis(redisClient); err != nil {
				log.Warn("close redis", zap.Error(err))
			}
		}()
		// 启动探测失败只告警：认证限流会由熔断器切到进程内兜底，
		// 不能因为一个可降级组件让登录入口整体启动失败。
		if err := platform.PingRedis(ctx, redisClient); err != nil {
			log.Warn("redis unavailable; auth rate limiting will use in-memory fallback",
				zap.Error(err))
		} else {
			log.Info("redis auth rate limiter ready",
				zap.String("addr", cfg.Redis.Addr),
				zap.Int("db", cfg.Redis.DB))
		}
		rateLimiters = auth.NewRedisLimiters(redisClient, log.Named("auth.rate_limit"))
	}

	authHandler := auth.NewHandlerWithLimiters(authSvc, !cfg.IsDev(), rateLimiters)
	log.Info("auth ready",
		zap.Duration("session_ttl", cfg.Auth.SessionTTL),
		zap.Bool("registration_open", cfg.Auth.RegistrationOpen()),
		zap.String("rate_limit_backend", cfg.Auth.RateLimitBackend))

	masterKey, err := chatmodel.LoadMasterKey(cfg.Crypto.MasterKey, cfg.App.DataDir)
	if err != nil {
		return fmt.Errorf("load master key: %w", err)
	}
	cipher, err := chatmodel.NewCipher(masterKey)
	if err != nil {
		return fmt.Errorf("init credential cipher: %w", err)
	}
	chats := newChatServices(cfg, db, cipher, indexes, sqlExecutor, embedding, log)
	if cfg.OAuth.Origin != "" {
		oauthClient := &oauth.Client{HTTP: (&platformmcp.Client{}).OAuthHTTPClient()}
		oauthStore := oauth.NewStore(db, cipher)
		authHandler.WithGitHub(oauthClient, oauthStore, auth.GitHubConfig{
			Origin: cfg.OAuth.Origin, ClientID: cfg.OAuth.GitHubClientID, ClientSecret: cfg.OAuth.GitHubClientSecret,
		})
		chats.mcp.WithOAuth(oauthClient, oauthStore, cfg.OAuth.Origin, auth.ValidateAuthorizationSessionTx)
	}

	// 任务表在业务层之前创建：knowledge 需要它判断"取消时任务排着队还是在跑"，
	// 消费端需要它写进度，两者共用同一个对象。
	taskRepo := task.NewRepository(db)

	knowledgeSvc := knowledge.NewService(
		knowledge.NewRepository(db),
		store,
		taskRepo,
		embedding,
		cfg.Storage.MaxUploadBytes,
		log.Named("knowledge"),
	)

	stopWorkers := startWorkers(ctx, cfg, db, rabbit, authRepo, taskRepo, knowledgeSvc, chats, indexes, log)
	defer stopWorkers()

	return serveHTTP(ctx, cfg.App, cfg.Auth.TrustedProxies, router.Deps{
		Health:         health,
		System:         system,
		Settings:       settings,
		Auth:           authHandler,
		RequireSession: auth.NewSessionMiddleware(authSvc),
		// 可信来源来自配置：反向代理改写 Host 时，Origin 与 Host 天然不等，
		// 合法请求会被误判成跨站。日志里会打出两组地址，便于排查。
		CheckOrigin: auth.CheckOrigin(cfg.Auth.AllowedOrigins, log.Named("auth")),
		Knowledge:   knowledge.NewHandler(knowledgeSvc),
		ChatModels:  chatmodel.NewHandler(chats.models),
		MCP:         mcp.NewHandler(chats.mcp),
		Ask:         chat.NewHandler(chats.chat),
		Todos:       todo.NewHandler(chats.todos),
		Memories:    memory.NewHandler(chats.memories),
		Stats:       stats.NewHandler(stats.NewRepository(db)),
	}, log)
}
