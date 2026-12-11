# 登录限流 Redis 滑动窗口：任务

Status: Implemented

依据：[需求](requirements.md) · [设计](design.md)。按依赖顺序拆成可单独验证的任务。先获审核，再一次实现一个任务；相关测试通过后勾选。

- [x] T-01：增加限流后端与可信代理配置
  - 对应需求：`R-01`、`R-06`、`R-07`、`NFR-06`
  - 改动文件：`backend/internal/config/config.go`、`backend/internal/config/validate.go`、`backend/internal/config/config_test.go`、`backend/.env.example`
  - 改动内容：新增 `AUTH_RATE_LIMIT_BACKEND`（默认 `memory`）和 `AUTH_TRUSTED_PROXIES`；校验后端取值、Redis 地址/DB/连接池、IP/CIDR。
  - 验收方式：`go test -race -count=1 ./internal/config`；非法值启动报错包含配置项名，空值使用默认值。
  - 结果：通过。覆盖默认值、大小写归一、代理地址解析和六类非法配置。

- [x] T-02：定义限流接口并实现内存滑动窗口
  - 对应需求：`R-01`、`R-03`、`R-04`、`R-05`
  - 改动文件：`backend/internal/auth/limiter.go`、`backend/internal/auth/memory_limiter.go`、`backend/internal/auth/memory_limiter_test.go`、`backend/internal/auth/service_test.go`
  - 改动内容：`Limiter` 接口返回 `(allowed, retryAfter)`；`MemoryLimiter` 用每个 key 的时间戳列表实现滑动窗口，拒绝时返回最早记录过期前的剩余时间；新增 `Limiters` 与 `NewMemoryLimiters`；保留关闭限流、独立 key 和定期清理过期 key。
  - 验收方式：`go test -race -count=1 ./internal/auth`；额度、窗口边界、独立 key、关闭限流、`retryAfter` 和并发上限均有断言。
  - 结果：通过。固定窗口边界翻倍用例由滑动窗口实现明确拒绝。

- [x] T-03：实现 Redis ZSET 滑动窗口
  - 对应需求：`R-02`、`R-03`、`NFR-01`、`NFR-02`、`NFR-03`、`NFR-04`
  - 改动文件：`backend/go.mod`、`backend/go.sum`、`backend/internal/auth/redis_limiter.go`、`backend/internal/auth/redis_limiter_test.go`
  - 改动内容：引入 `go-redis/v9` 和测试用 `miniredis`；Lua 脚本原子清理/计数/写入/TTL；唯一 member；Redis `TIME` 计分；500ms 超时；只记录放行尝试。
  - 验收方式：`go test -race -count=1 ./internal/auth -run 'TestRedisLimiter'`；覆盖滑动窗口、独立 key、TTL/过期。可选真实 Redis 冒烟由 `MINDOS_TEST_REDIS_ADDR` 控制，未配置时跳过。
  - 结果：通过。真实 Redis 下验证 Lua、TTL 和并发请求不超过额度。

- [x] T-04：实现共享熔断器与冷备内存兜底
  - 对应需求：`R-05`、`R-09`、`NFR-04`、`NFR-08`、`NFR-09`
  - 改动文件：`backend/internal/auth/breaker.go`、`backend/internal/auth/breaker_test.go`、`backend/internal/auth/redis_limiter.go`、`backend/internal/auth/redis_limiter_test.go`
  - 改动内容：新增共享熔断器（closed/open/half-open）；连续失败 3 次打开、冷却 10 秒、half-open 单探测；正常路径只写 Redis，不双写内存；熔断打开或 Redis 失败时调用同 scope 的 `MemoryLimiter`；恢复时清空降级期间的计数。
  - 验收方式：`go test -race -count=1 ./internal/auth -run 'TestRedisLimiter|TestRedisBreaker'`；覆盖状态迁移、并发单探测、正常路径不写内存、Redis 关闭降级、恢复后重新使用 Redis。
  - 结果：通过。`context.Canceled` 释放探测资格但不计为 Redis 故障；超时约 500ms 后降级。

- [x] T-05：接入认证入口并返回标准 429
  - 对应需求：`R-04`、`R-08`、`NFR-07`
  - 改动文件：`backend/internal/httpx/errors.go`、`backend/internal/auth/handler.go`、`backend/internal/auth/github_handler.go`、`backend/internal/auth/handler_test.go`
  - 改动内容：新增 `ErrRateLimited`；新增 `NewHandlerWithLimiters`；登录、注册、GitHub 登录使用新接口；拒绝时写 `Retry-After`（向上取整、最小 1 秒）；账号锁定仍用 `AUTH_ACCOUNT_LOCKED`。
  - 验收方式：`go test -race -count=1 ./internal/auth ./internal/httpx`；HTTP 测试断言 429、`RATE_LIMITED`、`Retry-After`；现有账号锁定/注册/GitHub 测试不变。
  - 结果：通过。三个入口均返回 `RATE_LIMITED` 和秒级 `Retry-After`。

- [x] T-06：装配 Redis 客户端与可信代理
  - 对应需求：`R-02`、`R-05`、`R-06`、`NFR-06`
  - 改动文件：`backend/internal/platform/redis.go`、`backend/cmd/server/main.go`、`backend/cmd/server/http.go`、`backend/cmd/server/main_test.go`
  - 改动内容：新增 Redis 客户端/Ping/Close；`AUTH_RATE_LIMIT_BACKEND=redis` 时创建并探测，失败只告警并降级；`serveHTTP` 调用 `SetTrustedProxies`，默认不信任转发头。
  - 验收方式：`go build ./...`、`go vet ./...`、`go test -race -count=1 ./cmd/server`；Gin 测试验证未配置代理时伪造 XFF 不生效、配置后生效。
  - 结果：通过。分别以 `memory`、Redis 可用和 Redis 不可达三种配置启动，后两者均未阻止服务监听。

- [x] T-07：同步文档与运维说明
  - 对应需求：`R-01`、`R-05`、`R-06`、`R-09`
  - 改动文件：`README.md`、`docs/architecture.md`、`docs/history.md`、`deployments/docker-compose.yml`、`backend/.env.example`
  - 改动内容：说明 `memory`/`redis` 切换、ZSET 滑动窗口、熔断与降级行为、`AUTH_TRUSTED_PROXIES` 的代理后必配要求；更新 Redis 注释和本次验证记录。
  - 验收方式：按 README 在本地分别以 `memory` 和 `redis` 启动；检查启动日志中的 `rate_limit_backend`；确认文档命令与实际配置项一致。
  - 结果：通过。启动日志分别输出 `rate_limit_backend=memory` 和 `rate_limit_backend=redis`；Redis 不可达时记录降级告警后继续启动。实际 HTTP 登录验证中，未配置可信代理时伪造 `X-Forwarded-For` 无法绕过限流；启用 Redis 和可信代理后第 11 次登录返回 429，key 落在转发后的客户端 IP 上，ZSET 为 10 条成员、TTL 约 59 秒。

- [x] T-08：执行完整门禁
  - 对应需求：全部
  - 改动文件：无（只运行验证）
  - 验收方式：
    - `cd backend && go build ./... && go vet ./... && go test -race -count=1 ./...`
    - 提供 `MINDOS_TEST_DSN` 时确认真库集成测试未被跳过。
    - 提供 `MINDOS_TEST_REDIS_ADDR` 时确认 Redis 冒烟通过。
    - `cd frontend && npm run lint && npm run test && npm run build`（本次无前端改动，仍跑回归）。
    - 记录未执行项及原因，不把跳过写成通过。
  - 结果：通过。在 `MINDOS_TEST_DSN` 与 `MINDOS_TEST_REDIS_ADDR` 下后端全量测试全绿，真库迁移/账号集成用例未跳过；前端 lint、129 个测试和构建全部通过。
