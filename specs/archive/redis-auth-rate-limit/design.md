# 登录限流 Redis 滑动窗口：设计

Status: Implemented

需求入口：[requirements.md](requirements.md)。在对应章节注明需求编号；不适用的章节写明原因。

## 方案与取舍

- 改造前现状：
  - `backend/internal/auth/limiter.go` 是进程内固定窗口计数器，`Handler` 持有三个 `*Limiter`。
  - `backend/internal/auth/handler.go` 和 `github_handler.go` 在入口处调用 `Allow(c.ClientIP())`。
  - `backend/internal/config/config.go` 已有 `RedisConfig`，`deployments/docker-compose.yml` 已包含 Redis 服务，但应用尚未引用。
  - `backend/cmd/server/http.go` 未调用 `SetTrustedProxies`。Gin 1.12 默认信任所有代理，`ClientIP()` 会采信 `X-Forwarded-For`。
  - 限流拒绝复用 `httpx.ErrAccountLocked`，没有 `Retry-After`。
- 选定方案：
  - 定义 `auth.Limiter` 窄接口：`Allow(ctx, key) (allowed bool, retryAfter time.Duration)`。
  - 保留 `MemoryLimiter` 作为默认实现和 Redis 故障兜底。它是**冷备**：启动时创建，但正常请求不写内存；只有 Redis 调用失败或熔断打开时才使用。
  - 新增 `RedisLimiter`：每个限流器一个 scope，使用 ZSET + Lua 原子脚本实现滑动窗口。
  - 新增共享熔断器：Redis 连续失败达到阈值后打开，冷却期内直接走内存；冷却结束后 half-open，只允许一个探测请求。
  - `cmd/server` 根据 `AUTH_RATE_LIMIT_BACKEND` 选择 `memory` 或 `redis`；Redis 启动探测失败只告警，不阻止服务启动。
  - 新增 `httpx.ErrRateLimited`（`RATE_LIMITED`, HTTP 429），拒绝时写 `Retry-After`。
  - 新增 `AUTH_TRUSTED_PROXIES`，默认空表示不信任代理头；`serveHTTP` 调用 `engine.SetTrustedProxies`。
- 备选：
  - **Redis 固定窗口 INCR + EXPIRE**：实现更简单，但窗口边界会放行约两倍额度，不满足滑动窗口语义。
  - **Redis 滑动窗口计数（两个桶加权）**：内存更省，但边界精度和实现复杂度都高于 ZSET，当前登录量级不需要。
  - **只保留内存实现、不引入 Redis**：单实例足够，但无法解决多实例额度放大和进程重启丢计数。
  - **直接连接数据库计数**：每次登录多一次数据库写，且清理和并发控制更重，不适合高频前置限流。

## 接口定义

| 需求 | 调用方与接口 | 请求与校验 | 响应、错误和兼容性 |
| --- | --- | --- | --- |
| R-01 | `auth.NewHandler` / `auth.NewHandlerWithLimiters` | 默认构造使用 `NewMemoryLimiters()`；调用方也可注入自定义 `Limiters` | 默认行为与现有版本一致 |
| R-02 | `auth.Limiter.Allow(ctx, key)` | `key` 为客户端 IP；`ctx` 透传请求上下文；Redis 实现内部 500ms 超时 | 返回 `(allowed, retryAfter)`；Redis 错误时转内存实现 |
| R-04 | `POST /auth/login`、`POST /auth/register`、`POST /auth/github/start` | 现有请求体不变 | 新增 429 `RATE_LIMITED`；响应头 `Retry-After` 为向上取整的秒数，最小 1；`AUTH_ACCOUNT_LOCKED` 继续只表示账号锁定 |
| R-06 | `serveHTTP` / `cmd/server` | `AUTH_TRUSTED_PROXIES` 为逗号分隔 IP/CIDR | 空值调用 `SetTrustedProxies(nil)`；非法值启动失败；不改变现有路由和响应信封 |
| R-07 | `config.Load` / `validate` | 新配置项参与严格解析 | 非法后端、非法代理地址、Redis 配置缺失时启动报错，错误信息包含配置项名 |

## 数据模型

无数据库变更。Redis 只保存限流窗口：

- key：`mindos:auth:rate:<scope>:<client_ip>`，`scope` 为 `login`、`register`、`github` 之一。
- 类型：ZSET。
- member：随机 UUID，保证同一毫秒的多次尝试不被覆盖。
- score：尝试时间的 Unix 毫秒。
- TTL：窗口长度（60 秒），每次脚本执行后刷新。
- 清理：脚本内 `ZREMRANGEBYSCORE` 删除 `now - window` 及更早的成员。
- 事实源：Redis 只做限流判定，不参与账号锁定、会话或审计；账号锁定仍以 PostgreSQL `users.failed_logins` / `locked_until` 为准。

## 核心流程

1. 请求进入 `/auth/login`、`/auth/register` 或 `/auth/github/start`。
2. Handler 取 `c.ClientIP()`。若请求来自不可信来源，Gin 只返回连接地址；只有配置在 `AUTH_TRUSTED_PROXIES` 中的代理，其 `X-Forwarded-For` / `X-Real-IP` 才会被采信。
3. Handler 调用对应 `Limiter.Allow(ctx, ip)`。
4. 内存实现：
   - 按 key 保存窗口内最近若干次允许的时间戳；每次先丢弃滑出窗口的旧记录。
   - 未达 limit 时记录本次并放行；达到 limit 时返回 false，以及最早一条记录滑出窗口前的剩余时间。语义与 Redis 滑动窗口一致，不会在窗口边界放行双倍额度。
5. Redis 实现：
   - 生成唯一 member；在 Lua 脚本中原子执行清理、计数、写入和 TTL 设置。
   - 未达 limit：`ZADD` 后返回允许。
   - 达到 limit：不写入新成员，读取最老成员 score，返回拒绝和建议等待时间。
   - 脚本错误、超时或 Redis 不可用：记录限频告警，调用同一实例的内存实现。
6. Handler 收到拒绝：写 `Retry-After`，返回 `RATE_LIMITED` 429；收到允许则继续原有绑定参数、认证和会话逻辑。
7. 认证成功或失败后的账号锁定逻辑不变。

## 内存兜底与熔断

内存兜底采用“冷备”，不做双写：

- 启动时每个 scope 创建一个 `MemoryLimiter`，但正常路径只访问 Redis。
- 只有 Redis 调用返回错误，或熔断器不允许本次探测时，才调用对应 scope 的内存实现。
- Redis 恢复后不把内存计数合并回 Redis；降级期间的计数只影响当前进程。
- 降级期间每个实例各自计数，全局额度约等于“实例数 × 单实例额度”，不是严格共享；这是可用性优先的取舍。
- 内存实现同样使用滑动窗口，降级只改变额度的共享范围，不改变窗口边界语义。

熔断器由三个认证限流器共享（登录、注册、GitHub 登录共用一份连接状态），状态机如下：

| 状态 | 进入条件 | 请求行为 | 退出条件 |
| --- | --- | --- | --- |
| closed | 初始状态；上一次探测成功 | 访问 Redis；失败计数清零 | 连续失败达到阈值（建议 3 次）后进入 open |
| open | 连续失败达到阈值 | 直接走内存，不访问 Redis | 冷却时间（建议 10 秒）到期后进入 half-open |
| half-open | open 冷却结束 | 只允许一个请求探测 Redis，其余请求走内存 | 探测成功进入 closed；失败回到 open 并重新计时 |

实现约束：

- 熔断状态用互斥锁保护；half-open 的探测资格用同一把锁抢占，保证只有一个探测请求。
- 探测成功时关闭熔断，并清空该 scope 的 `MemoryLimiter`，丢弃降级期间的旧计数，避免下次故障沿用过期窗口。
- 调用方主动取消请求（`context.Canceled`）不计入 Redis 失败；连接错误、超时、脚本错误和异常返回值计入失败。
- 熔断状态变化记录一条日志即可，不按请求重复打印。
- 熔断参数建议先固定为 3 次失败、10 秒冷却，不新增环境变量；如果部署环境需要调优再配置化。

## 异常路径

| 场景 | 预期状态和保护 | 恢复或终止策略 | 验证方式 |
| --- | --- | --- | --- |
| Redis 连接失败 | 连续失败达到阈值后熔断；登录入口仍可用，降级为每实例内存限流 | 熔断 open 期间不再访问 Redis；冷却后 half-open 探测，成功恢复共享限流 | miniredis 关闭后断言熔断与内存额度 |
| Redis 调用超时 | 单次最多等待约 500ms；超时计入失败，达到阈值后打开熔断 | open 期间直接走内存，避免每个请求重复等待超时 | 超时测试或关闭服务模拟 |
| 并发请求 | Lua 脚本原子执行，不允许两个请求同时看到旧计数后都写入 | Redis 单线程执行脚本；并发测试断言允许次数不超过 limit | 真实 Redis 并发冒烟（提供地址时） |
| 熔断 half-open 并发 | 只允许一个请求探测 Redis，其余走内存 | 探测成功关闭熔断；失败重新打开并重新计时 | 并发测试断言仅一个探测请求 |
| 正常路径误写内存 | Redis 正常时不调用内存计数 | 内存只在 Redis 错误或熔断打开时使用；不双写 | 单测断言正常路径后内存计数为空 |
| 进程重启 | 内存计数丢失；Redis 窗口保留 | 配置 Redis 时重启后仍按原窗口限流；内存模式接受计数重置 | 单测/人工检查 |
| 同一毫秒多次尝试 | member 使用 UUID，不会被 ZADD 覆盖 | 每次允许的尝试都保留独立成员 | 单测检查 ZSET 成员数 |
| 代理配置缺失 | 不采信 XFF；所有用户共享代理地址额度 | 部署者补充 `AUTH_TRUSTED_PROXIES` 后恢复按真实 IP 计数 | Gin 引擎级测试 |
| 配置非法 | 启动失败，错误包含配置项名 | 修正 `.env` 后重启 | 配置校验测试 |
| Redis 中残留 key | TTL 到期自动删除 | 无需手工清理；排障可按键前缀删除 | miniredis TTL 断言 |

## 对现有模块的影响

- `backend/internal/auth`：新增 `Limiter` 接口、`MemoryLimiter`、`RedisLimiter`、`Limiters`；Handler 构造增加注入入口；三个认证入口改用新签名。
- `backend/internal/httpx`：新增 `ErrRateLimited`；不改变现有错误信封。
- `backend/internal/config`：新增 `AUTH_RATE_LIMIT_BACKEND`、`AUTH_TRUSTED_PROXIES` 及校验。
- `backend/internal/platform`：新增 Redis 客户端创建、Ping 和关闭函数。
- `backend/cmd/server`：按配置选择限流后端；`serveHTTP` 设置可信代理。
- `backend/go.mod` / `go.sum`：新增 `github.com/redis/go-redis/v9`；测试新增 `github.com/alicebob/miniredis/v2`。
- `backend/.env.example`、`README.md`、`docs/architecture.md`、`docs/history.md`、`deployments/docker-compose.yml`：补充配置和运维说明。
- 前端：无代码改动；现有错误模型会把 429 的 `message` 展示给用户，不展示 `request_id`。
- 必须保持不变的路径：账号锁定仍由数据库状态决定；注册关闭、GitHub 登录、CSRF 校验、会话 Cookie 行为不变。

## 待确认问题

- TODO-01：已确认（2026-12-11）：默认后端为 `memory`，保留单实例零配置可用。
- TODO-02：已确认（2026-12-11）：可信代理修正纳入本次，否则 R-06 无法成立。
- TODO-03：已确认（2026-12-11）：接受可用性优先，Redis 故障降级到进程内限流。
- TODO-04：已确认（2026-12-11）：增加 `MINDOS_TEST_REDIS_ADDR` / `MINDOS_TEST_REDIS_DB` 集成测试，未配置时跳过。
- TODO-05：已确认（2026-12-11）：额度本次固定，不新增配置项。
- TODO-06：已确认（2026-12-11）：Redis key 保留明文 IP，便于排障；Redis 属于部署者内网。
- TODO-07：已确认（2026-12-11）：熔断固定为连续失败 3 次、冷却 10 秒，暂不配置化。
- TODO-08：已确认（2026-12-11）：内存兜底为冷备，正常路径只写 Redis，不双写。
