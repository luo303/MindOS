# MindOS

**AI-Powered Personal Knowledge & Action Workspace**

> 让知识拥有记忆，让记忆驱动行动。

MindOS 是一个多用户、集中部署的 AI 个人工作空间：团队统一部署一套服务，所有用户通过浏览器访问，每个账号有独立的知识库、问答记录和模型配置。应用把文档、笔记变成可检索的知识，从对话提炼可修订的长期记忆；Agent 用知识与记忆回答问题，并可在审批后修改待办。

它不是聊天工具的壳，区别在于三件事必须成立：

- **知识可追溯**：带引用的知识库回答可从引用点回文档分块。
- **记忆可修订**：记忆有版本、有来源、能合并、能作废，不是只增不改的碎碎念。
- **行动可确认**：Agent 的写操作先出审批单，人点了才落库，每次工具调用都有审计。

## 能力概览

| 模块 | 做什么 | 状态 |
|---|---|---|
| 账号 | 注册、登录、登出、改密码；按用户隔离知识、问答与模型配置 | 已实现 |
| Knowledge | 文档/笔记入库、解析、切分、分块向量化、管理、异步任务链路、混合检索与带引用问答 | 已实现 |
| Memory | 开放式长期记忆、按账号跨会话召回、候选确认、手动维护、版本与来源 | 已实现 |
| Agent | Go 原生循环、工具调用、预算闸门、版本化快照、批量审批 | 已实现 |
| 外接 MCP | 公网 Streamable HTTP，设置启用后自动用于对话，逐工具授权及外部写入审批 | 默认关闭 |
| 待办 | 个人待办管理；Agent 写工具通过批量审批 | 已实现 |
| 会话上下文 | 近期消息；启用 ES 时可补滚动摘要和相关历史原文 | 已实现 |

## 技术栈

| 层 | 选型 |
|---|---|
| 后端 | Go 1.27 + Gin |
| 数据访问 | GORM（链式 API）+ pgx |
| 数据与检索 | PostgreSQL 16 + pgvector 为事实库；Elasticsearch 为可选读模型；MinIO 保存导入文件原文 |
| 异步 | PostgreSQL `outbox` / `tasks` + RabbitMQ |
| Agent | Go 原生 ReAct、PostgreSQL JSON 快照、OpenAI 兼容请求 SDK |
| 实时 | SSE（流式回答与执行轨迹） |
| 模型 | OpenAI 兼容 API，LLM 与 Embedding 均可替换 |
| 前端 | React + TypeScript + Vite + Tailwind CSS + shadcn/ui + ECharts |
| 部署 | 服务端集中部署，Docker + Docker Compose；用户通过浏览器访问 |

## 仓库结构

```text
mindos/
├── backend/                 Go 服务（module: github.com/luo303/mindos/backend）
│   ├── cmd/server/          进程入口：装配与启停
│   ├── cmd/migrate/         SQL 迁移执行
│   ├── internal/
│   │   ├── auth/            账号、密码哈希、会话、登录态中间件
│   │   ├── config/          配置加载与校验
│   │   ├── logging/         zap 初始化
│   │   ├── httpx/           统一响应与错误（零依赖叶子包）
│   │   ├── middleware/      RequestID / Logger / Recovery
│   │   ├── platform/        PostgreSQL、文件存储、MQ、模型客户端
│   │   ├── knowledge/       文档、解析、切分、检索
│   │   ├── memory/          记忆提炼、合并、召回
│   │   ├── agent/           原生循环、工具、预算、审批、审计
│   │   ├── chat/            会话、消息、SSE
│   │   ├── todo/            个人待办
│   │   ├── chatmodel/       对话模型配置
│   │   ├── approval/        审批记录
│   │   ├── outbox/          可靠投递
│   │   ├── dispatch/        消费编排
│   │   ├── task/ reaper/    任务状态与对账
│   │   ├── handler/ router/ 协议层与路由表
│   └── migrations/          SQL 迁移
├── frontend/                React 应用（Vite + TS + Tailwind + shadcn/ui）
│   ├── src/api/             统一 API 客户端、错误模型、接口类型
│   ├── src/app/             路由表、应用外壳、模块元数据
│   ├── src/pages/           六页 + 404
│   └── src/components/ui/   shadcn/ui 基础组件
├── deployments/            基础设施 Compose
├── docs/                   现行架构与开发记录
└── specs/archive/          旧设计与历史评测
```

模块边界、数据模型和关键流程见 [现行架构](docs/architecture.md)。

## 快速开始

前置：Go 1.27、Node 24（本机验证用 24.22.1）、Docker。

```bash
# 1. 准备配置（只需一次；.env 已被 gitignore）
cp -n backend/.env.example backend/.env
#    可选：填 EMBEDDING_* 启用语义向量（不填则文档只切分、不向量化）
#    硅基流动免费模型：BASE=https://api.siliconflow.cn/v1  MODEL=BAAI/bge-m3  再填自己的 API_KEY

# 2. 启动基础设施（在仓库根目录执行）
docker compose --env-file backend/.env -f deployments/docker-compose.yml up -d

# 3. 执行迁移并启动服务
cd backend
go run ./cmd/migrate up          # 执行迁移（0012/0013 会清空旧的单用户业务数据）
RES_OPTIONS='timeout:1 attempts:1' go run ./cmd/server  #参数是避免dns解析过久，超时直接换下一个

# 4. 创建第一个账号
#    注册默认关闭。临时把 backend/.env 里的 AUTH_REGISTRATION 改成 open，
#    打开 http://localhost:5173/register 注册，注册完改回 closed 并重启服务。
#    之后新增用户都走同一个开关；没有邮箱验证，也没有找回密码。

# 5. 前端（另开终端，在仓库根目录）
cd frontend
npm ci
npm run dev                      # http://localhost:5173，/api 代理到 8080
```

验证：

```bash
curl -i http://localhost:8080/healthz     # 存活探针，不检查依赖
curl -i http://localhost:8080/readyz      # 就绪探针，检查 PostgreSQL，不可用返回 503
curl -i http://localhost:8080/api/v1/documents   # 未登录：401 AUTH_REQUIRED
```

### 常见启动问题

**配置值写错时服务不会带病启动。** 例如：

```text
mindos: load config: parse config: invalid DB_PORT: must be an integer, got "not-a-number"
```

整数、布尔值和 duration 都按严格规则解析；只有未设置或空白值才使用默认值。多个配置同时写错会一次列出，按报错中的配置项名修正 `.env` 或进程环境变量即可。

- 布尔值接受 `1/0`、`true/false`、`yes/no`、`on/off`，不接受 `maybe`。
- duration 必须带单位，例如 `10s`、`500ms`、`30m`。
- 进程环境变量优先于 `.env`，修改 `.env` 前先确认没有同名环境变量覆盖。

**忘记密码没有自助入口。** 本项目没有邮箱验证与找回流程。集中部署场景下由部署者直接在库里重置：

```bash
# 生成一个 bcrypt 哈希（成本 12），再写回 users.password_hash
go run ./cmd/migrate version   # 先确认库连得上
docker exec -it mindos-postgres psql -U mindos -d mindos -c "select id, email from users"
```

把新哈希写进 `users.password_hash` 后，该账号的旧密码立即失效（会话不受影响，可在设置页退出登录）。

**请求 panic 时仍应有完整访问日志。** 日志中会同时出现：

```text
panic recovered   # 含 request_id、panic 值和堆栈
http request      # 含同一个 request_id、method、path、status=500、latency_ms
```

若只有 `panic recovered` 而没有对应 `http request`，说明中间件顺序被改坏了，应保持 `RequestID → Logger → Recovery`。前端返回统一 `INTERNAL` 信封，不暴露 panic 细节。

常用命令（工作目录 `backend/`）：

```bash
go build ./...                  # 编译
go vet ./...                    # 静态检查
go test -race -count=1 ./...    # 测试
go fmt ./...                    # 格式化
go mod tidy                     # 整理依赖
```

基础设施（在仓库根目录执行）：

```bash
docker compose --env-file backend/.env -f deployments/docker-compose.yml up -d
docker compose --env-file backend/.env -f deployments/docker-compose.yml ps
docker compose --env-file backend/.env -f deployments/docker-compose.yml logs -f
docker compose --env-file backend/.env -f deployments/docker-compose.yml down      # 保留数据
```

> PostgreSQL 镜像为 `pgvector/pgvector:pg16`。已有数据的环境升级前先备份并确认迁移路径；清空数据卷不是常规升级步骤。

## Outbox 与知识库 ES 同步

新版本只有 RabbitMQ 确认发布且未退回消息才写 `outbox.status=1`；历史 `sent` 不补认。消费失败且重试已持久化时 ACK，由 Outbox 延迟投递；无法持久化时 NACK 重新入队。`consumed_messages.failure_code` 非空表示已记录的终止原因；旧回执不区分成功与放弃。切分和向量化仍看 `tasks`，知识库 ES 的结果单独看 `document_search_sync`。

RabbitMQ 尚未启动、连接中断或发布确认超时时，后端会在后台退避重连。连接恢复后会重建发布通道和消费者订阅，不需要重启后端。未确认的消息保留在 Outbox，不因通道故障扣减投递重试次数；恢复后用原 `message_id` 重发。发布确认超时不代表消息一定没送达，仍可能收到重复消息。

升级时停旧实例，执行迁移至 `0033`。若使用 `SEARCH_BACKEND=es`，新版本知识库改读 `<prefix>-knowledge-chunks`；从 `backend/` 运行 `go run ./cmd/knowledge-index-reconcile --drain` 回填并确认没有待处理或失败项，再启动新实例，避免索引未齐时对外提供搜索。旧知识库索引不会被自动删除。

- `go run ./cmd/knowledge-index-reconcile`：只读检查 `pending`、`running`、`synced` 和 `failed` 数量，可指定 `--document-id`。排查单条可查看 `document_search_sync.desired_version`、`applied_version`、`last_error`。
- `go run ./cmd/knowledge-index-reconcile --retry-failed`：修复依赖故障后重排失败项；后台补扫会处理。需要重建索引时，确认目标索引正确后用 `--rebuild` 重排全部版本和删除墓碑，可在停服务期间配合 `--drain`。
- 同步记录不是当前索引的独立校验；如果索引在已同步后被人工清空或替换，须主动重建，不能只看历史 `synced`。PG 从备份恢复后也不能把新旧版本混写到原索引。

## 长期记忆 ES 召回

`SEARCH_BACKEND=es` 时，长期记忆的新版本同步到独立的 `<prefix>-memories` 索引，PG 仍是事实库。聊天 `search_memory` 默认仍走原生检索；切换时保留 `MEMORY_ES_RECALL_ENABLED=false`，先完成回填和发布验收：

```bash
cd backend
go run ./cmd/memory-index-reconcile            # 只检查，不写索引
go run ./cmd/memory-index-reconcile --apply    # 补写缺失或落后的当前版本
go run ./cmd/memory-index-reconcile            # 再次核对；可加 --owner-id <id>
```

先确保新版本消费者已全部部署、ES 别名和写入权限可用。核对 `missing`、`behind`、`ahead`、`failed` 均为 0。ES 版本领先 PG 快照时命令报错：业务写入稳定后重查，若仍领先（例如 PG 从备份恢复），不强制降版，保持召回关闭并先重建索引。用部署环境的脱敏样本确认效果和同步延迟，再设 `MEMORY_ES_RECALL_ENABLED=true` 并重启。启用后候选只来自 ES，PG 只做可见性、版本校验及正文读取：一路失败用另一路，均失败时不回退 PG。回退只需将该开关设回 `false` 并重启，索引同步仍继续；不需要数据库迁移。

本机回填、召回对照与聊天验证的样本、运行条件和结果见 [长期记忆召回验收记录](specs/archive/memory-es-recall/evaluation.md)。

## 使用 GitHub 登录

1. 完成数据库迁移 `0040`。在 GitHub 的 **Settings → Developer settings → OAuth Apps** 创建应用，Authorization callback URL 填写 `https://你的 MindOS 域名/api/v1/auth/github/callback`。
2. 在 `backend/.env` 中配置 `OAUTH_PUBLIC_ORIGIN`（浏览器访问 MindOS 的同源地址）、`AUTH_GITHUB_CLIENT_ID` 和 `AUTH_GITHUB_CLIENT_SECRET`。生产走 HTTPS，开发可使用 `http://localhost:5173`。反向代理需同源转发 `/api`，回调访问日志应省略查询串。
3. 登录页选择 **使用 GitHub 登录**。开启 `AUTH_REGISTRATION=open` 时，首次登录会用 GitHub 的已验证主邮箱创建专属账号。之后按 GitHub 的数字用户 ID 进入这个工作区。使用同一邮箱的密码账号有自己的工作区。

升级到 `0040` 时，旧 GitHub 绑定和受影响密码账号的登录会话会被删除。重新用密码登录即可访问原来的数据。原先通过 GitHub 注册的专属账号继续使用原有工作区。若需要恢复旧绑定，请在升级前保留备份。存在同邮箱的独立账号时，旧版本的全局唯一索引无法恢复，回滚会保留账号并报错。

从 `OAUTH_PUBLIC_ORIGIN` 对应的地址发起登录。配置为 `http://localhost:5173` 时，浏览器也从该地址打开 MindOS，GitHub 回调地址填写 `http://localhost:5173/api/v1/auth/github/callback`。回调失败可在后端按响应头 `X-Request-ID` 查找 `github oauth callback failed` 日志中的 `stage`。

## 登录限流与可信代理

登录、注册和 GitHub 登录按客户端 IP 限流：登录 10 次/分钟、注册 5 次/分钟、GitHub 登录 10 次/分钟。超限返回 HTTP 429、错误码 `RATE_LIMITED` 和 `Retry-After`；账号连续失败触发的临时锁定仍返回 `AUTH_ACCOUNT_LOCKED`，两者含义不同。

- 默认 `AUTH_RATE_LIMIT_BACKEND=memory`，计数只在当前进程内，适合单实例部署。
- 多实例部署设为 `redis`。三个入口共享 Redis ZSET 滑动窗口，任意 60 秒内最多对应额度。Redis 连接失败达到阈值后熔断，冷却期间退回进程内限流；恢复后自动探测并清空降级期间的计数。Redis 暂时不可用不会阻止服务启动。
- 部署在 nginx、Caddy 等反向代理后，必须把代理地址（IP 或 CIDR，逗号分隔）写入 `AUTH_TRUSTED_PROXIES`。留空表示不信任 `X-Forwarded-For` / `X-Real-IP`；此时所有用户会共享代理地址的额度，审计里的客户端 IP 也会变成代理地址。

## 外接 MCP

1. 部署者先按下文升级数据库，再在后端配置 `MCP_ENABLED=true` 并重启；默认关闭。单轮 `/ask` 不加载 MCP。
2. 打开 **设置 → MCP 连接**，填写服务的公网 HTTPS Streamable HTTP 实际端点。使用 Bearer 时填写令牌本身。令牌加密保存。支持 OAuth 的服务按下文配置客户端。
3. 点击 **测试并刷新**发现工具。连接行的权限快捷键可直接选「始终询问」（读写都先问你）、「允许只读工具」（只读免询问、写工具仍需审批）或「允许所有工具」（全部免询问，风险更高）；也可以展开工具逐项设置。「信任为只读」只适用于声明只读且非破坏性的工具。选择「允许所有工具」须确认高风险，成功后会 Toast 提醒，Lore 可直接执行写入/删除类工具且不生成审批批次；所有调用仍会审计。更新工具定义后需重新授权。授权完成后勾选 **用于对话**。
4. 每条 Lore 聊天消息都按当前设置装配已启用连接中的全部授权工具。Lore 按需调用，外部服务会接收工具参数，可能包含模型从当前上下文中选出的内容。已完成轮次的长期记忆提炼只接收用户原文。
5. 外部需审批操作与待办共享审批批次。核对目标和完整参数再批准。如果显示「结果未知」，应到目标系统核对，MindOS 不自动重发。

Lore 以 `AGENT_CONTEXT_WINDOW`（默认 `128000`）、`AGENT_OUTPUT_RESERVE` 和 `AGENT_CONTEXT_MARGIN` 检查每次模型请求。单个对话模型可填写自己的上下文窗口覆盖部署默认。`AGENT_MAX_STEPS` 控制单轮生成次数。MCP 工具与内置工具共用每轮 24 次调用限制。修改配置后重启后端；模型窗口配置保存到数据库。

**MCP OAuth** 使用独立回调 `https://你的 MindOS 域名/api/v1/mcp/oauth/callback`。配置 `OAUTH_PUBLIC_ORIGIN` 后，在服务商注册对应回调，再在连接里选择 **OAuth** 并填写客户端 ID。机密客户端同时填写客户端秘密和服务商给出的授权服务 Issuer。保存后点 **授权**，同意后回设置发现并配置工具。到期时使用服务商颁发的 refresh token 续期。解除授权会移除 MindOS 本地凭据、停用连接并清空工具授权。首版支持预注册客户端。授权服务需按 RFC 9207 在回调中声明 Issuer。服务商使用公共客户端或 `client_secret_basic`，只声明 `client_secret_post` 时使用该方式。

GitHub MCP 的端点是 `https://api.githubcopilot.com/mcp/`，Issuer 是 `https://github.com/login/oauth`，客户端使用登记了 MCP 回调的 GitHub OAuth App。GitHub 的元数据省略令牌鉴权方式时，MindOS 按其文档将凭据放进表单。回调失败可按响应头 `X-Request-ID` 在后端访问日志中查找 `mcp oauth callback failed`。

若授权发现接近 20 秒后超时，检查运行后端的环境能否及时解析并访问 MCP 端点和 Issuer。Linux 本地开发时，如果系统 DNS 响应慢，可在 `backend/` 下用 `RES_OPTIONS='timeout:1 attempts:1' GODEBUG=netdns=cgo go run ./cmd/server` 临时复测。环境变量在启动后端的命令中生效。

百炼 WebSearch 使用服务商提供的 SDK 地址和 `DASHSCOPE_API_KEY`。MCP 接入范围为公网 HTTPS Streamable HTTP。

### 内置服务商（部署方配置）

GitHub、Notion、GitLab、Asana 的 MCP 元数据由迁移 `0042` 种入 `mcp_providers` 表，部署方通过 `backend/cmd/mcp-provider` 补齐 OAuth 凭据并开启；目录和凭据都存数据库，新增/修改服务商**无需重新发布或重启**。`client_id` 明文存，`client_secret` 用应用主密钥加密（与服务器同一把密钥和 AAD），命令不回显秘密。命令与服务器读取同一份 `backend/.env`（数据库地址、主密钥），所以工作目录为 `backend/`：

```bash
# 查看四个内置服务商及配置状态（configured=true 才可连接）
go run ./cmd/mcp-provider list

# 在服务商处创建 OAuth App，回调地址填 https://你的 MindOS 域名/api/v1/mcp/oauth/callback
go run ./cmd/mcp-provider set github --client-id=<your-client-id> --client-secret=<your-client-secret>
go run ./cmd/mcp-provider enable github

# 停止提供某服务商（不影响已经建立的连接与授权；需清凭据时同时传空两个 flag）
go run ./cmd/mcp-provider disable github
go run ./cmd/mcp-provider set github --client-id= --client-secret=
```

要点：

- `set` 只改已有行；新增表中没有的服务商直接用 `psql` 向 `mcp_providers` 插入一行（必填列见迁移 `0042`），随后 `set` 补凭据、`enable` 开启。`enable` / `disable` 只是 `UPDATE enabled` 的封装，不是唯一入口——直接改库里的 `enabled` 列同样立即生效。
- `--client-id` 与 `--client-secret` 必须同时给出或同时传空（表 CHECK 约束保证两列状态一致）。端点参数只接受公网 HTTPS，`localhost` 和私网地址会被拒绝。
- `delete <slug>` 只能删除没有连接引用的服务商；仍被连接引用时命令会拒绝并提示先断开。`list` 永远不输出秘密明文或密文。
- 主密钥必须和服务器保持一致：主密钥丢失后 `mcp_providers` 里的客户端秘密无法解密，需要重新 `set`。用户侧一键连接和固定端点的授权流程见后文对应小节。

验证百炼时优先用设置页的「测试并刷新」，不会调用搜索工具。也可在 `backend/` 下使用 `go test -count=1 -v ./internal/platform/mcp -run '^TestPublicMCPManualSmoke$'`，先在本地环境设置真实端点 `MINDOS_MCP_SMOKE_ENDPOINT` 及轮换后的 `DASHSCOPE_API_KEY`。这只验证发现。若要再验证一次查询，额外提供已核实的只读工具名 `MINDOS_MCP_SMOKE_READ_TOOL` 与 JSON 参数 `MINDOS_MCP_SMOKE_READ_ARGS`；不要传秘密或个人数据作为查询参数。

停用功能后先处理活动 MCP 审批，再回退到不识别 MCP 快照的版本。数据库回滚会清除相应 MCP 配置或执行回执，不能撤销已经发出的外部操作。

## 数据库迁移

迁移文件在 `backend/migrations/`，命名对齐 golang-migrate（`0001_xxx.up.sql` / `0001_xxx.down.sql`），由 `cmd/migrate` 执行。**`server` 启动时不会自动迁移**。当前版本需要 `0040`。升级前先按下文处理旧审批并停用旧实例，执行迁移后再启动新版本。

| 命令（工作目录 `backend/`） | 作用 |
|---|---|
| `go run ./cmd/migrate up` | 按版本号顺序执行所有未应用的迁移 |
| `go run ./cmd/migrate down` | 回滚最近一个已应用的迁移（执行对应 `.down.sql`） |
| `go run ./cmd/migrate version` | 打印当前版本与 dirty 标记 |
| `go run ./cmd/migrate force N` | 仅把版本号改写为 N 并清除 dirty，**不执行任何 SQL** |

`0039` 为数据库表和列补齐中文注释。执行 `go run ./cmd/migrate up` 后，在数据库客户端刷新结构即可查看表与字段的说明。后续新表和新增字段的注释随各自迁移交付。

`up` 与 `down` 都先写 `schema_migrations.dirty = true`（事务外），再在事务内执行 SQL，成功后清除标记。版本号记录在 `schema_migrations` 表，重复 `up` 不会重复建表；`force` 只用于人工确认后的恢复，不当日常命令用。

### 中断后处于 dirty 状态怎么处理

`version` 输出 `dirty=true, version=N` 表示第 N 个迁移执行到一半进程就没了（Ctrl+C、断网、被 kill）。工具会拒绝继续执行，这是设计如此——它无法判断半个迁移做了什么。

1. `go run ./cmd/migrate version` 确认 dirty 与版本号。
2. 打开 `migrations/` 里第 N 个迁移的 `.up.sql`，连库核对该文件里的语句是否**全部**生效。
3. 全部生效：`force N`；完全没生效：`force N-1` 后重跑 `up`；只生效一部分：手工把该迁移补完或撤干净，再 `force N`（补完）或 `force N-1`（撤净）。
4. 恢复后 `GET /api/v1/system/status` 的 `migration.state` 应回到 `ok`。

**不要直接改 `schema_migrations` 表**：dirty 标记的意义就是拦住自动继续，改表等于绕过唯一的保护。

### 常见迁移错误

- `migrate: query schema_migrations: sql: no rows in result set`：空库首次迁移时表还不存在。已修复（按“未初始化”处理），若再遇到说明代码被回退。
- `ping postgres 127.0.0.1:5432/mindos: ...`：库没起或 `.env` 的连接参数不对，先 `docker compose ... ps` 再看 `logs postgres`。
- `migrate: dirty at version N`：见上一节。

## 文档导航

| 文档 | 内容 |
|---|---|
| [AGENTS.md](AGENTS.md) | 开发约定、验证命令和规格驱动开发流程 |
| [docs/architecture.md](docs/architecture.md) | 现行模块、关键约定、数据模型与流程 |
| [specs/archive/README.md](specs/archive/README.md) | 已落地的历史设计、取舍与评测；不作现行规格 |
| [docs/history.md](docs/history.md) | 开发记录：已完成的能力、设计取舍、故障演练结果、已知限制 |
| [frontend/README.md](frontend/README.md) | 前端开发约定、目录结构、测试写法 |
| [frontend/CONVENTIONS.md](frontend/CONVENTIONS.md) | 前端编码规范：导出、渲染、类型、命名、组件复用 |
| [docs/design/frontend-state.md](docs/design/frontend-state.md) | 前端状态分层、SSE 生命周期、按会话流式与失败诊断 |

## 当前状态

已完成：工程基线（配置、日志、中间件、探针、优雅关闭）、数据库迁移与系统状态、前端骨架、文本文档入库（Markdown / TXT / 笔记）、文档管理（幂等导入、删除、重索引、分类与标签筛选）、异步任务链路（事务写 outbox → RabbitMQ → 消费端更新 tasks，含退避重试、取消、崩溃恢复与兜底对账）、分块向量化（切分后排 `document.embed` 任务，`vector(1024)` + HNSW，支持重建与批量回填）。

多轮会话与待办审批、Linear 风格深色优先界面、命令面板与键盘导航、工作台统计图表与跨模块活动流、Markdown 正文、会话级流式恢复和失败诊断也已完成。

向量模型是可选的：`EMBEDDING_*` 三项全空时导入照常，向量状态显示 `skipped`；配置后点「补齐向量」即可为已有文档补算。设计取舍见 [分块向量化归档](specs/archive/embedding.md)。

**不设路线图**：接下来做什么由使用者决定，不预先排期。已经做过的事、当时的设计取舍与已知限制记在 [docs/history.md](docs/history.md)。

## 贡献

提交遵循 Conventional Commits，subject 与 body 使用中文，一次提交只做一件事。开始开发前请先阅读 [AGENTS.md](AGENTS.md)。
