package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/config"
	"github.com/luo303/mindos/backend/internal/handler"
	"github.com/luo303/mindos/backend/internal/middleware"
	"github.com/luo303/mindos/backend/internal/migrate"
	"github.com/luo303/mindos/backend/internal/platform"
	"github.com/luo303/mindos/backend/internal/router"
)

// newEngine 装配全局中间件。Logger 放在 Recovery 外层，让 panic 转成 500 后仍能记录访问日志。
//
// trustedProxies 为空表示不信任任何代理头，ClientIP 直接使用连接地址。
// Gin 默认信任所有代理，若不显式设置，客户端可以伪造 X-Forwarded-For
// 绕过登录限流，审计里的 client_ip 也会失真。
func newEngine(log *zap.Logger, trustedProxies []string) (*gin.Engine, error) {
	engine := gin.New()
	if err := engine.SetTrustedProxies(trustedProxies); err != nil {
		return nil, fmt.Errorf("set trusted proxies: %w", err)
	}
	engine.Use(
		middleware.RequestID(),
		middleware.Logger(log),
		middleware.Recovery(log),
	)
	return engine, nil
}

func newSystemHandler(db *gorm.DB, pingTimeout time.Duration, runner *migrate.Runner, store *platform.MinIOStore) *handler.SystemHandler {
	return handler.NewSystemHandler(
		version,
		func(ctx context.Context) error {
			return platform.DBPing(ctx, pingTimeout, db)
		},
		func(ctx context.Context) (bool, error) {
			return platform.VectorExtensionPresent(ctx, db)
		},
		func(ctx context.Context) (handler.MigrationInfo, error) {
			st, err := runner.Version(ctx)
			if err != nil {
				return handler.MigrationInfo{}, err
			}
			latest, err := runner.Latest()
			if err != nil {
				return handler.MigrationInfo{}, err
			}
			return handler.MigrationInfo{
				Current: st.Version,
				Latest:  latest,
				Dirty:   st.Dirty,
			}, nil
		},
		// 运行期复查 MinIO：启动成功不代表一直可用，
		// 容器被 OOM、卷被卸载、网络分区都会让它中途变坏。
		store.Health,
	)
}

// embeddingProbe 适配探针结果。未配置模型时返回 nil，让 handler 响应 MODEL_NOT_CONFIGURED。
func embeddingProbe(e *platform.Embedder) handler.EmbeddingProbeFunc {
	if e == nil {
		return nil
	}
	return func(ctx context.Context) (handler.EmbeddingProbe, error) {
		res, err := e.Probe(ctx)
		if err != nil {
			return handler.EmbeddingProbe{}, err
		}
		return handler.EmbeddingProbe{
			Model:      res.Model,
			Dimensions: res.Dimensions,
			LatencyMS:  res.Latency.Milliseconds(),
		}, nil
	}
}

func serveHTTP(ctx context.Context, cfg config.AppConfig, trustedProxies []string, deps router.Deps, log *zap.Logger) error {
	engine, err := newEngine(log, trustedProxies)
	if err != nil {
		return err
	}
	router.Register(engine, deps)

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           engine,
		ReadHeaderTimeout: 5 * time.Second,  // 防止 Slowloris 类攻击
		ReadTimeout:       15 * time.Second, // 包含读 body 的时间
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// 在自己的 goroutine 里启动监听，主 goroutine 负责等待信号。
	serverErr := make(chan error, 1)
	go func() {
		log.Info("http server listening", zap.String("addr", srv.Addr))
		// ListenAndServe 是阻塞的，正常情况下永不返回；
		// 唯一让它返回的是 Shutdown，此时返回 http.ErrServerClosed——
		// 这是"正常关闭"的信号，不是错误，所以用 errors.Is 排除它。
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	// 等待"退出信号"或"服务异常退出"，谁先来处理谁。
	select {
	case err := <-serverErr:
		if err != nil {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	case <-ctx.Done():
		log.Info("shutdown signal received, draining connections",
			zap.Duration("timeout", cfg.ShutdownTimeout))
	}

	// 优雅关闭：停止接受新连接，给在途请求留出完成时间。
	//    注意必须用独立的 context：根 ctx 已经取消了，拿它去做超时会立即返回。
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close() // 超时则强制关闭，丢弃剩余连接
		return fmt.Errorf("graceful shutdown: %w", err)
	}

	log.Info("mindos stopped")
	return nil
}
