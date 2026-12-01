# AGENTS.md

本文件是本仓库的**开发准入约定**，每次会话开始前必读。
它不是愿景文档：**与代码冲突时，要么改代码，要么改本文件，不允许长期不一致。**

## 0. 不同 AI 会话的统一工作流

目标是让换一个会话、换一个模型，仍然按同一套流程工作，而不是靠用户重复交代。

每次开始任务前：

1. 读本文件、`frontend/CONVENTIONS.md`、`frontend/README.md`，以及与任务相关的 `docs/design/` 和 `docs/history.md`。
2. 执行 `git status --short`。不要覆盖未提交改动；先读目标文件和测试，不凭记忆改代码。
3. 先定位再修改：看请求日志、SSE 的 `error.detail` / `request_id`、测试或最小复现。不要先把执行错误猜成“模型厂商错误”。
4. 先搜索现有实现（`grep` / `glob`）再新建。禁止重复造 Button、Modal、Drawer、Markdown、流式状态 store。
5. 一次只做一个主题，最小改动；跨层行为变更必须同时补测试和文档。
6. 收尾门禁：后端 `go build ./...` + `go vet ./...` + `go test -race -count=1 ./...`；前端 `npm run lint` + `test` + `build`。未跑必须说明原因。
7. 文档同步完成、验证通过后，按第 9 节自主规划并完成本地提交，不等用户另下提交指令。
8. 行为、配置、命令、组件约定变化时，同步更新本文件、`frontend/README.md`、`CONVENTIONS.md` 或 `docs/design/`。文档与代码冲突时，当次改动内解决。
9. 危险操作（`git push`、改 remote、`reset --hard`、删除数据）先问，不擅自执行。

## 1. 项目是什么

**MindOS：AI 个人知识与行动管理系统。** 文档、网页、笔记进来变成可检索的知识；对话与活动里提炼出可修订的长期记忆；Agent 拿着知识与记忆回答问题、拆解目标、调用工具执行任务。多用户、本地优先。

一句话：**让知识拥有记忆，让记忆驱动行动。** 它不是聊天套壳：知识要能回到原文、记忆要能回到来源、行动要能回到审批、Agent 每一步要能回放。

四个必须做对的工程难点：

| 业务问题 | 技术手段 | 关键机制 |
|---|---|---|
| 多格式文档要能被语义召回 | 解析 → 切分 → embedding → 向量与全文混合检索 | 幂等入库、分块策略、RRF 融合、引用定位 |
| 记忆会重复、冲突、过期 | 显式提炼 + 版本链 + 合并 | 相似度阈值、supersede 链、来源追溯 |
| Agent 不能失控、不能烧钱、要能中断恢复 | 步数 / token / 单次调用超时 + checkpoint | 原生 Go 循环、批量审批、版本化快照与工具审计 |
| 长任务不能与 HTTP 生命周期绑死 | outbox + RabbitMQ 派发 + tasks 对账 | 死信重投、积压观测、断连取消 |

**多租户是硬边界**：一个账号就是一个隔离域。业务表必须有 `owner_id`（指向 `users.id`），
所有面向用户的查询必须带它，且条件**不可选**——写成 `if ownerID > 0` 视同越权漏洞。
组织/团队空间、角色权限矩阵仍是后置能力；提前引入 `workspace_id` 与成员表算越界。

技术主线：Go + Gin + GORM + PostgreSQL 16（pgvector）+ Elasticsearch（检索读模型）+ RabbitMQ + Redis（按需）+ 原生 Agent Runtime；前端 React + TypeScript + Vite + Tailwind + shadcn/ui。

**当前状态（2026-11-24）：文档入库、异步任务链路、分块向量化、ReAct 自主检索问答、多轮会话（阶段 1/2/3：热层 + 滚动摘要 + ES 冷层召回），以及注册登录与按用户隔离已完成并验证。** 原文只存 MinIO；PG 是事实库，Elasticsearch 是检索读模型（`mindos-chunks` / `mindos-messages`，BM25 + kNN + 应用侧 RRF）；文档切分/向量化/删除经 outbox → RabbitMQ → indexer 写 ES，消息落库后排 upsert + 异步 embedding，冷层按 `seq < hotStart` 召回原文并补相邻消息；摘要每 12 条积压触发，认领/提交/释放防并发。`POST /ask` 走原生 Go Agent（ReAct 循环，模型自主调用 `search_knowledge`，可选 `query_knowledge` 走独立只读角色 + RLS）+ SSE 流式回答；引用只做展示映射，对话模型配置存库（AES-256-GCM 加密），问答落 `qa_runs`。**2026-12-01 更新：** Agent 全部走原生 Go 循环；写待办按同一次模型响应组成审批批次，前端收齐决定后一次提交，从 PostgreSQL 的 `agent_approval_batches` JSON 快照恢复。同一会话在审批结束前不能继续提问，已提交的工具写入不重做。启动要求迁移 `0031`，退役不删除历史审批与旧快照。详见 `docs/design/native-agent-runtime.md`。前端已支持亮/暗主题、Markdown 回答与知识库正文、会话级流式状态和失败诊断（SSE 带 `request_id` / `detail`）。**不预设路线**：接下来做什么由使用者决定，已做过的事、设计取舍与已知限制见 `docs/history.md`，设计见 `docs/design/overview.md`、`docs/design/embedding.md`、`docs/design/rag.md`、`docs/design/search-architecture.md` 与 `docs/design/conversation-memory.md`。

## 2. 仓库结构与命令

长期记忆 v2 独立于 `chat.ConversationMemory`：`internal/memory` 管理开放记忆、版本、来源和待确认候选。已完成轮次通常在会话空闲 5 分钟后通过 `memory.extract_batch` outbox 异步提炼，持续活跃时在最老已完成轮次等待 20 分钟后也可派发；SSE 不等待模型判断。默认自动保存明确的新事实，推断、重叠及修改需要确认。账号可切换仅建议或关闭，会话可单独关闭长期记忆。确认必须校验基础版本；候选、归档、过期和旧版本不注入模型。细节见 `docs/design/memory-v2.md`。

```text
mindos/
├── backend/        Go 服务（独立 module：github.com/luo303/mindos/backend）
├── frontend/       React 应用（Vite + TS + Tailwind + shadcn/ui）
├── deployments/    基础设施 compose（PostgreSQL+pgvector / RabbitMQ / Redis）
└── docs/           设计、计划
```

代码实际位于 WSL：`/home/xhh/go/src/GoForge`（物理目录名保留，不代表产品名）。
Windows 侧经 `//wsl.localhost/Ubuntu/home/xhh/go/src/GoForge` 访问。

`go` / `gofmt` / `gopls` 已全局可用（`/etc/profile.d/go.sh` 与 `/usr/local/bin` 软链），命令里不写绝对路径。
Windows 侧编辑器经 UNC 读取会有延迟，**以 WSL 内 `go build` 输出为准**；怀疑缓存陈旧时先 Reload 再判断。

**所有 Go 命令的工作目录都是 `backend/`**：

| 命令 | 用途 |
|---|---|
| `go build ./...` | 编译全部包 |
| `go vet ./...` | 静态检查 |
| `go test -race -count=1 ./...` | 单元测试（必须带 `-race`） |
| `go run ./cmd/server` | 启动服务（读取 `backend/.env`） |
| `go run ./cmd/migrate up` | 执行数据库迁移 |
| `go build -o bin/mindos ./cmd/server` | 编译可执行文件 |
| `docker compose --env-file backend/.env -f deployments/docker-compose.yml up -d` | 启动基础设施（在仓库根执行） |

前端命令（工作目录 `frontend/`）：`npm run dev` / `build` / `lint` / `test`，编码规范见 `frontend/CONVENTIONS.md`，项目约定见 `frontend/README.md`。**环境归属：Docker 与数据库由项目所有者自行在 Windows 侧启动**，不代为安装，不在 WSL 内搭替代环境绕过依赖。

Go 版本：`go.mod` 声明 1.27.0，工具链 go1.27.1。不为用新特性抬高 go directive。

## 3. 模块边界（模块化单体）

按业务领域分包，不按技术层平铺；每个模块自带 model / repository / service / handler。

```text
cmd/server → router → <module>/handler → <module>/service → <module>/repository → <module>/model
                            ↘                    ↘
                          httpx               platform（PG / MQ / LLM / 存储）
agent  → 各模块 service（受控读写）      worker → 各模块 service
```

| 目录 | 只做这些 | 绝对不做 |
|---|---|---|
| `cmd/server` | 读配置、建依赖、装配、启停 | 业务逻辑、SQL |
| `internal/router` | 路由表、404/405 | 构造依赖、认识 service |
| `internal/knowledge` | 文档、分块、解析、检索 | HTTP 细节、模型调用之外的编排 |
| `internal/memory` | 提炼、去重合并、召回 | 直接改别人的表 |
| `internal/action` | 目标、计划、任务、依赖 | 直接调模型 |
| `internal/chat` | 会话、消息、SSE 推送 | 认识模型 SDK 或执行工具 |
| `internal/agent` | 原生循环、工具、预算、审批提案、快照契约 | 认识 gin、写 HTTP 响应 |
| `internal/ctxbuild` | 上下文组装与 token 预算 | 发起模型调用 |
| `internal/insight` | 周期总结与分析 | 修改知识/记忆原文 |
| `internal/job` `internal/worker` | 任务表、派发、消费 | 写 HTTP 响应 |
| `internal/auth` | 账号、密码哈希、会话、登录态中间件 | 认识业务模块；在 handler 里拼业务 SQL |
| `internal/platform` | 连接、健康检查、客户端封装 | 任何业务语义 |
| `internal/httpx` | 响应结构、错误类型 | **引用项目内任何包**（叶子包） |

五条最容易破的边界：① `httpx` 不 import 任何 `internal/*`，否则 main、中间件、handler 会形成环；② 跨模块只能调对方 service 的导出方法，**不许 import 对方的 repository 与 model**；③ `agent` / `worker` 里不出现 `gin`，`chat/handler` 里不出现模型 SDK；④ `platform` 里不出现 `document` / `memory` / `task` 之类的业务词；⑤ `auth` 只认识 `users` / `sessions`，不 import 任何业务模块。

## 4. 硬性约束（必须）

1. **单一主库**：事实只写 PostgreSQL（含 pgvector）；Elasticsearch 仅作检索读模型，不承载事务/事实。不引入独立向量数据库、不引入第二种 ORM。
2. **GORM 只用链式 API**（`db.WithContext(ctx).Where(...)`），不混用 `gorm.G[T]` 泛型 API。
3. **依赖手工装配**：全部在 `cmd/server/main.go` 用 `NewXxx()` 逐层传参，不引入 Wire / Dig / 反射容器。
4. **构造函数返回具体类型**，接口由**使用方**按需定义。
5. **对外响应只走 `httpx`**：`OK` / `Created` / `Fail` / `Abort`，不手写 `c.JSON` 拼裸 map。
6. **`context.Context` 逐层传递**：handler 传 `c.Request.Context()`，worker 传 job 级 ctx，一路到 repository 与模型调用。
7. **每个外部调用必须带超时**：DB、MQ、LLM、Embedding、文件解析、HTTP client。
8. **错误必须可追溯**：`fmt.Errorf("...: %w", err)` 或 `httpx.Error.Wrap`；不把底层错误原文返回客户端。
9. **资源必须关闭、goroutine 必须有退出路径**：连接池、`resp.Body`、`sql.Rows`、上传文件打开即 `defer Close()`；后台 goroutine 靠 `ctx.Done()` 退出并自带 `defer recover()`。
10. **Agent 上限**：`max_steps`、token 预算、单次外部调用超时必须同时存在；不设整轮 wall-clock 超时，避免长回答流到一半被截断。
11. **工具调用必须留痕**：每次调用写 `tool_audits`；写类工具必须过审批门。
12. **改动收尾门槛**：后端 `go build ./...` + `go vet ./...` + `go test -race ./...` 全绿；前端 `npm run lint` + `test` + `build` 全绿；端到端验证跑通。
13. **隔离条件不可选**：仓储里的 `owner_id` 只能用 `Where("owner_id = ? AND ...", ownerID, ...)` 写死。
    写成"有值才加条件"的那一天，就是全库泄漏的开始。零值应查不到任何行，而不是查到所有行。
14. **异步链路例外**：worker / consumer 按 id 直查（id 来自内部 outbox 消息，不是客户端），
    这类方法命名带 `Internal` 或在注释里写明信任边界，handler 不得调用。
15. **新增租户表必须带 `owner_id NOT NULL`**，子表通过父表约束，跨表读必须 JOIN 父表并带 owner 条件；
    迁移测试会扫 `information_schema` 检查这一点（白名单见 `docs/design/multi-tenancy.md`）。

## 5. Never（明确禁止）

**语言层面**
- **只用标准写法**：语法与第三方库照官方文档 / 官方示例的惯用姿势；不猜、不炫技、不用未文档化 API。
- 引入新依赖前确认官方 README 有可照抄示例、维护活跃；不为小功能引入重型框架。
- 不用 `io/ioutil`、不用 `interface{}`（写 `any`）、不用 GOPATH 模式。
- 没有第二个实现、也没有测试替身需求时，**不写接口**，直接用具体类型。
- 不用全局可变状态；不在 `init()` 里建连接、读配置、起 goroutine；不用 panic 做流程控制；不复制含 `sync.Mutex` 的结构体。

**数据层面**
- **成本用整数最小单位（`cost_micros`，微单位）**，token 数用 `int64`，禁止 `float64` 记账。
- 列表查询必须显式列名或说明理由，禁止模糊 `SELECT *` 进生产路径。
- 禁止 handler 里出现 SQL、事务或 `*gorm.DB`。
- 时间统一 UTC（`NowFunc` 已配好），禁止依赖本地时区。
- **禁止"先查再改"做并发控制**：任务领取必须走条件更新或行锁。
- 配置只走 `.env` + 环境变量，不引入 YAML/TOML 配置文件与 viper 类库。
- `.env.example` 里不允许出现代码尚未读取的配置项（占位即失实）。

**工程层面**
- 不提交 `.env`、真实密码、模型 API Key、加密密钥。
- 不引入 Makefile / 构建脚本 / 任务运行器，不引入微服务拆分、Service Mesh、复杂部署平台：一律 `go`、`npm`、`docker compose` 原生命令。
- 不为凑代码量增加功能；一个提交只做一个主题。
- 不在未经确认的情况下重构已完成功能的结构。

**Agent 层面**
- 不允许"模型说完了就执行"：Agent 写工具一律生成审批请求，人确认后才落库。长期记忆的独立提炼流程允许在用户选择的自动模式下保存符合边界的新事实，不授予任何工具权限。
- 不允许把整段对话向量化当记忆；记忆只能由提炼流程产出结构化记录。
- 不允许无上限重试模型：重试次数与预算一起判。
- 不允许 API Key 明文入库或进日志；密钥只从环境变量读，落库即加密。

## 6. 代码风格

注释密度高于常规项目：**面向首次接触 Go 的读者，读到不懂的语法就能在原地看懂**；用中文，解释 why 和机制而不只是 what，`// 自增` 这类无信息量注释不要。

- Go 特有语法（指针接收者、方法集、接口隐式实现、`defer`、闭包、channel）就近写明：是什么、为什么这样写、与 Node/TS 的差别、易错点。
- 并发、`context`、`defer`、接口、指针语义五类代码必须写清边界条件。
- 导出标识符必须有文档注释，以标识符名开头；包级说明写在包声明上方。
- 不保留注释掉的代码；包名短小全小写无下划线；多单词文件名用下划线；错误信息小写开头、不带结尾标点。
- 中间件一律返回 `gin.HandlerFunc` 的闭包形式。
- 数据库错误统一走 `TranslateError` 翻译后的 `gorm.ErrDuplicatedKey` 等，不解析 PG 错误码字符串。
- **测试与被测代码同包同目录**（`foo.go` + `foo_test.go`），不建 `test/` 子目录（那条规则只适用前端）。Go 按包发现测试，换目录即换包：实测挪进子目录后 `undefined: Block`，原包 `no tests to run`，且 `go test -cover` 只统计导出符号。测试夹具放 `testdata/`，工具链会自动忽略。
- **不维护逐行代码导读文档**：讲机制、讲取舍写进代码注释与 `docs/design/`，不另建 `docs/guide` 这类逐行讲解文件。

## 7. 响应与错误约定

```json
{ "code": "OK", "message": "success", "data": {}, "request_id": "..." }
```

- 成功 `code=OK`，HTTP 200/201；异步受理用 202。
- 失败 `code` 取预定义错误码，HTTP 状态码与语义一致。
- `message` 面向使用者：已知失败说明原因和下一步，用稳定的 `code` 驱动前端逻辑。`INTERNAL` 固定返回通用中文提示；开发环境也不向客户端返回 panic 或底层异常，凭 `request_id` 查服务端日志。
- 预定义错误集中在 `internal/httpx/errors.go`，新增错误码必须加在这里。
- `*httpx.Error` 是模板：`WithMessage` / `Wrap` **必须返回副本**，不得修改包级变量。
- `request_id` 由中间件写入三处：`gin.Context`、标准库 `context`、响应头，缺一不可。
- SSE 接口不走信封：事件体统一 `{"type":"...","seq":n,"payload":{}}`；`seq` 只用于客户端排序校验，断线即结束、暂不续传。
- SSE 接口的存活不受 `http.Server.WriteTimeout` 限制：流开始后用 `http.NewResponseController().SetWriteDeadline(零值)` 清掉本请求的写截止，超时由业务自己的超时配置兜底（普通接口仍受全局 WriteTimeout 保护）。

### 7.1 日志与可观测性

- **每个 HTTP 请求都必须有访问日志**：method、path、query、status、latency、request_id、client_ip；4xx 用 Warn，5xx 用 Error。
- 客户端主动取消连接不是服务端错误：`context.Canceled` 以 499 结束并记为 `http request canceled`（debug），不得记成 500。
- 后台轮询（reaper / outbox relay / 任务扫描）只在**实际处理了数据或出错**时记录；空转不打印。逐条 SQL 日志默认关闭，`DB_LOG_SQL=true` 只用于临时排查。
- SSE 的 `error` 事件必须包含 `code`、`message`、`retryable`、`request_id`，仅在有安全诊断信息时带 `detail`（稳定分类和可用的上游状态码）。模型失败优先展示脱敏限长的结构化 `message`，不返回原始响应体；服务端 `agent run failed` 日志使用同一个 `request_id` 供排查。
- 前端错误提示只展示可读的 `message` 与可用操作，不渲染 `request_id`、运行编号、技术错误码或 `detail`。这些字段留在接口响应和日志中，不要求用户理解或提供。
- 不记录请求体、响应体、API Key、密码、完整 Cookie。
- 写类工具必须留痕；审批、checkpoint、工具名和失败原因要能通过 request_id 关联到一次 run。

### 7.2 前端流式与状态

- 服务端状态走 TanStack Query；正在生成的回答属于“会话的临时状态”，放模块级 store（当前是 `frontend/src/pages/chat/live.ts`），不能只放在页面组件的 `useState`。
- **按实体建模**：生成状态按 `conversationId` 判断，禁止用一个全局 `pending` 代表所有会话。A 会话生成中不能让 B 会话历史加载被阻塞。
- SPA 内切换页面不应 abort 正在进行的 SSE；路由卸载只解除 UI 订阅，后台流继续。只有整页刷新/关闭浏览器才会断开 HTTP 连接。不要在没有产品决策时添加“卸载即 abort”。
- 历史、已结束的 SSE 快照和 live 流按会话合并：结束时先缓存轮次，再清掉 live；把 messages 查询标脏（`refetchType: 'none'`），下次进入用消息 ID 合并回读结果。
- 多个会话可以各自生成，controller 必须按会话保存；停止按钮只停止当前会话。
- 写工具审批中断时，审批前已流出的正文必须落 `agent_approval_batches.partial_answer`；pending 时不要把 live turn 清掉，审批恢复流也必须按会话接入 live，最终 assistant 消息要合并 partial + resumed。同批逐项决策，全部选定后只发一次批量请求。
- 长文本统一使用 `components/markdown.tsx`，不要在页面里重新写一套 Markdown 解析；HTML 默认转义。
- 由用户触发的一次性操作结果使用共享 Toast，不长期占据页面；需修正输入或现场重试的错误留在 Alert 或失败态，不同时弹 Toast。提示不展示请求编号等诊断信息。
- 更完整的状态分层与两次流式 bug 复盘见 `docs/design/frontend-state.md`。


## 8. 新增一个接口 / 一个工具的固定流程

**接口**

1. `internal/<module>/model.go` 定义模型（显式 `TableName`、`time.Time`、金额与 token 用整数）。
2. `backend/migrations/` 写 SQL 迁移（正向 + 回滚）。
3. `internal/<module>/repository.go` 写数据访问（只收 `context.Context` + 参数）。
4. `internal/<module>/service.go` 写业务规则与事务边界。
5. `internal/<module>/handler.go` 写绑定与校验（`binding` tag），从 `auth.PrincipalFrom(c)` 取当前用户，
   把 `ownerID` 显式传给 service，用 `httpx` 输出。
6. `internal/router/router.go` 在 `Deps` 加字段，挂到 `/api/v1` 的 `authed` 分组下（默认需要登录）。
7. `cmd/server/main.go` 完成装配。
8. 用真实 curl 跑通成功路径 + 至少一个失败路径，贴出响应。

**工具**

1. 在 `internal/agent/tools.go` 定义工具：名称、描述、参数结构体（JSON Schema）、`risk` 等级（`read` / `write`）。
2. 只调用模块 service，不直接碰 repository。
3. 写类工具必须接审批门；读类工具必须带条数与字符上限；补一条"参数非法"测试，确认坏参数不会传给模型。

## 9. Git 约定

**一次提交只做一件事**——标准是"能否用一句 Conventional Commit 说清"。

- `feat` / `fix` / `refactor` / `test` / `docs` / `chore` 不混提。
- **重构与行为变更分开**：先 `refactor:`（测试仍全绿），再 `feat:`。
- 新功能与其单元测试可同一次提交；给其他模块补测试单独 `test:`；格式化、依赖升级、注释修正单独 `chore:`。

**信息**：格式 `type: 中文描述`，type 保留英文关键字，subject 与 body 全部中文；禁写 `update`、`fix bug`。

### 9.1 自动本地提交 SOP

**本仓库默认授权**：修改完成且适用的收尾门禁通过后，由执行者自主拆分并创建本地提交，不用逐次征求同意。只问答、只评审或用户明确要求不提交时不创建提交。默认留在当前分支，不推送、不合并。

1. 开工前用 `git status --short --branch` 和 `git diff --staged` 记录已有更改；只提交本次任务的改动，不覆盖或带入他人的改动和暂存内容。无法安全分离时先说明，不动用户的暂存区。
2. 按主题规划提交：实现、配套测试和同步说明可同提；独立的重构或规范更新另提。
3. 跑第 0 节的适用门禁。失败先修复再复验；必需验证无法执行时说明原因并保留未提交改动，不能把未验证当作通过。
4. 明确选择文件或补丁暂存，避免用 `git add -A` 把整个工作区带入。提交前用 `git status --short`、`git diff --staged --check` 和 `git diff --staged` 检查范围、格式、敏感信息和临时调试代码。
5. 用中文说明改了什么、为什么、如何验证。提交后用 `git log` 和 `git status --short --branch` 核对提交及剩余改动，交付时报告提交哈希、验证结果和未跑的检查。

**禁止**：`git push`、改 remote、`--force`、`--amend` 已推送提交、`reset --hard`；危险操作先问。

## 10. 当前已知问题（待修，勿遗忘）

| 位置 | 影响 | 处理时机 |
|---|---|---|
| `AGENT_MAX_STEPS` / `AGENT_TOKEN_BUDGET` | 配置会被解析并显示在设置页，但 Agent Builder 仍使用 `agent.DefaultLimits()` 的工具/迭代/token 常量；改 .env 不会改变实际预算 | 接线或移除配置前，必须在本节保留说明；排查预算时以代码常量为准 |

早期已关闭：panic 请求访问日志丢失、配置类型错误静默回退、客户端取消被记成 500、工具预算耗尽被归为 upstream_error。新问题按“位置 / 影响 / 处理时机”追加到本节。

## 11. 迭代方式

**不预设路线**：做什么、先做什么由使用者决定，文档里不排阶段计划。

**一次改动做完整**：功能范围内一次做全（含空态、加载态、失败态），收尾时可编译、可启动、可验证；质量优先，不设工期，宁可暂停，不留半成品，不留只有 API 没有界面的成果。
