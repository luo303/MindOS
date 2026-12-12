# MindOS 开发约定

MindOS 是一个多用户、集中部署的 AI 个人知识与行动工作空间：团队统一部署一套服务，用户通过浏览器访问，每个账号拥有独立的数据空间。它把文档和笔记变成可检索的知识，从对话中提炼可修订的长期记忆；Lore 用这些信息回答问题，写待办前必须经过人工审批。

## 1. 开工前

- 先看 `git status --short --branch`、`git diff --staged`、相关代码和测试。不要覆盖或提交别人的改动。
- **代码、配置和迁移是现状的依据。** 文档冲突时以代码为准；未核实的内容标记 `TODO` 并列入问题清单。定位问题先找日志、`request_id`、SSE 安全诊断或最小复现，不先猜模型故障。
- 前端开发先读 [前端 README](frontend/README.md) 与 [前端规范](frontend/CONVENTIONS.md)；模块、数据和关键流程见 [现行架构](docs/architecture.md)，取舍和踩坑见 [开发记录](docs/history.md) 与 [历史归档](specs/archive/README.md)。历史方案不是现行实现指南。

## 2. 技术栈

| 层 | 仓库配置 |
| --- | --- |
| 后端 | Go 1.27.0（本机验证用 1.27.1）、Gin 1.12、GORM 1.31 + pgx v5 |
| 存储与检索 | PostgreSQL 16 + pgvector 为事实库；可选 Elasticsearch 8.15.3 读模型；MinIO 存导入文件原文 |
| 异步 | PostgreSQL `outbox` / `tasks` + RabbitMQ 3.13；Redis 7 在 Compose 中，不是问答必需组件 |
| Agent | Go 原生循环、OpenAI 兼容请求 SDK、PostgreSQL JSON 断点、SSE |
| 前端 | React 19、TypeScript 6、Vite 8、Tailwind CSS 4、shadcn/ui、React Router 8、TanStack Query 5、ECharts 6（按需加载） |
| 前端工具 | Node 24.22.1、npm 11.19.1 为本机验证版本；ESLint 10、Vitest 5 + Testing Library |

依赖版本以 [Go 模块](backend/go.mod)、[前端配置](frontend/package.json)、[npm 锁文件](frontend/package-lock.json) 和 [Compose](deployments/docker-compose.yml) 为准。验证统一用 npm，不混用两个锁文件来推断解析版本。

## 3. 目录

| 路径 | 职责 |
| --- | --- |
| `backend/cmd/server/`、`backend/cmd/migrate/` | 服务依赖装配与启停；独立 SQL 迁移入口 |
| `backend/internal/` | `auth` 账号；`knowledge` 内容与检索；`chat` 会话、批次恢复和 SSE；`agent` 原生循环与工具；`approval` 审批记录读取；`chatmodel` 模型配置；`memory` 长期记忆；`todo` 待办；`stats` 只读聚合统计 |
| `backend/internal/platform/`、`backend/internal/router/`、`backend/internal/httpx/` | 基础设施适配、路由装配、HTTP 响应与错误 |
| `backend/internal/{outbox,dispatch,task,reaper}/` | 投递、消费编排、任务状态与兜底对账 |
| `backend/migrations/` | 成对维护的数据库正向与回滚 SQL |
| `frontend/src/` | `app/` 路由与外壳、`pages/` 业务页、`api/` 接口、`components/` 共享组件、`test/` 测试基础设施 |
| `deployments/`、`docs/` | 本地基础设施配置；架构、设计和开发历史 |

## 4. 构建、运行和验证

在 `backend/` 执行：

```bash
cp -n .env.example .env          # 首次准备；不要覆盖已有配置
go run ./cmd/server              # 默认 :8080；要求已有基础设施与已升级的数据库
go build ./...
go vet ./...
go test -race -count=1 ./...
```

- 真实 PostgreSQL 集成测试需要显式提供 `MINDOS_TEST_DSN` 和可创建测试库的账号；未配置时相关测试会跳过。测试使用独立临时库，不对应用库执行迁移。
- 新建表和新增列须在同一条正向迁移中写入中文 `COMMENT ON TABLE` 或 `COMMENT ON COLUMN`。注释说明用途，关键字段注明取值、单位、空值含义或关联。调整已有字段含义时同步更新注释。迁移验收运行 `go test -race -count=1 -run TestSchemaCommentsIntegration ./internal/migrate` 检查完整的表和列覆盖。
- Docker 与数据库由项目所有者启动。基础设施和升级步骤见 [项目 README](README.md)。`go run ./cmd/migrate up` 是部署操作，不为验证命令擅自执行；不得清库或删除数据卷。

在 `frontend/` 执行：

```bash
npm ci                           # 首次或需要重新安装锁定依赖时
npm run dev                      # 默认 :5173；/api 代理到本机 :8080
npm run lint
npm run test
npm run build                    # 包含 tsc --noEmit；产物在 dist/
```

按影响范围执行门禁。跨层行为改动同时跑两端，并用真实环境验证相关成功及失败路径。依赖不可用时如实报告未跑或跳过的项，不将其写成通过。

## 5. 代码与安全边界

- Go 按领域分包；`cmd/server` 手工装配，`router` 只挂路由，handler 不写 SQL。跨模块通过服务或在装配层做适配，不跨模块直连 repository；`httpx` 不依赖项目其他包，`agent` 不依赖 Gin。
- 使用链式 GORM API，由使用方定义所需窄接口。请求/任务 `context.Context` 向下传递，外部调用设超时；回收资源，不在数据库事务中等待外部模型。错误保留 `%w`，日志不记密钥、Cookie 或原始模型响应。
- `owner_id` 是每个账号的硬边界。面向用户的读写显式带账号条件，零值不得取消过滤；子表按归属键或父表隔离。只有来源可信的内部任务可按内部 ID 处理，入口注明信任边界。跨账号资源按不存在处理。
- HTTP 使用 `httpx` 信封。SSE 保留 `type`、`seq`、`payload`；错误有可读文案和 `request_id`，安全 `detail` 留给排查。前端不向用户展示技术诊断字段。
- Agent 有模型轮次、工具次数、token 预算和单次调用超时，不以整轮超时截断流。工具调用要审计；写工具需等同批审批结果收齐才恢复，聊天里的「批准」不授权。旧 `agent_checkpoints` 只留历史，新断点在 `agent_approval_batches`。
- 前端复用已有 shadcn 控件、Markdown 和 Toast。服务端状态走 TanStack Query；SSE live 状态按会话存放，SPA 卸载只取消订阅，不中断请求；停止只作用于当前会话。普通回答流断开不等于支持重连。
- Go 测试与被测包同目录；前端测试放对应的 `test/` 子目录。新增或改变行为先补可复现测试，跨层变更同步更新相关文档。

## 6. 禁止事项和已知陷阱

- 不提交 `.env`、真实密钥或临时调试输出；模型密钥加密落库。不加重型框架或绕过隔离、审批和审计。
- 不擅自推送、改远端、重写历史或删除数据。用中文 Conventional Commit，一次一个主题，显式暂存改动；验证没过或审核未完成时不要把改动当成已交付。
- `AGENT_MAX_STEPS`、`AGENT_TOKEN_BUDGET` 会被读取，但运行时仍用 `agent.DefaultLimits()`；改 `.env` 不会改变实际预算。
- 开发代理必须保留原始 Host（`changeOrigin: false`），否则会触发 CSRF 检查。SPA 切页可保持 SSE；整页刷新会断流，已持久化的待审批批次仍可处理。
- 原生 Agent 升级前先处理旧待审批和未收口的旧已批准项，并停旧实例；`0031` 会阻止带活动旧审批的升级。细节见 [原生运行时归档](specs/archive/native-agent-runtime.md#8-迁移和回退)。

## 7. 规格驱动开发（SDD）

从**下一个新功能**开始，不为既有功能补写 spec。按行为变化及风险选模板，不按代码行数选：

| 规格 | 适用情况 |
| --- | --- |
| 完整版 | 跨模块或前后端协作的新流程，改变接口契约、数据模型或迁移，或涉及权限、审批、并发、重试与恢复等高风险边界。复制 [需求](specs/templates/requirements.md)、[设计](specs/templates/design.md)、[任务](specs/templates/tasks.md)。 |
| 精简版 | 单模块、低风险、可独立验收的小功能，不改变共享接口、持久化或权限边界。例如给已有列表增加本地筛选。复制 [lite.md](specs/templates/lite.md)。 |
| 不需要 spec | 恢复已有预期的小 bug、文案或样式微调、纯整理，或补展示现有接口已经返回的字段；前提是不改变契约和业务规则。仍需说明范围、按影响补测试并验证。 |

1. 把选定模板放到 `specs/active/<feature>/`，写清验收标准和任务。规格经项目所有者审核确认后才实现。
2. 一次只实现一个任务；对应测试通过后才勾选。没跑或被阻塞的不勾选，记录原因。
3. 实现中发现 spec 有误，先修订 spec，再改代码；影响已确认的需求或设计时，先重新确认。
4. 功能完成并通过验收后，将整个功能目录移到 `specs/archive/`，在 `requirements.md`（精简版为 `lite.md`）顶部标注 `Status: Implemented`。归档仅供追溯，以代码为准，不按历史规格反向修改代码。
