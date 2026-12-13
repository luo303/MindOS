# 内置常见 MCP 服务商：设计

Status: Draft

需求入口：[requirements.md](requirements.md)。在对应章节注明需求编号；不适用的章节写明原因。

## 方案与取舍

- 现状：
  - 连接由用户填写端点与 OAuth 客户端信息（`frontend/src/pages/settings/mcp-connection-dialog.tsx`）；后端 `Create` 校验 `OAuthClientID`/`OAuthClientSecret` 并把密钥加密存入连接（`backend/internal/mcp/service.go:123-170`）。
  - OAuth 授权使用 `DiscoverMCP` 动态发现，并要求授权响应包含 RFC 9207 `iss`（`backend/internal/mcp/oauth.go:188-194`；错误文案见 `oauth_handler.go:27`）。
  - 连接表没有「来源服务商」概念；同一账号可建任意多条同类连接（`backend/migrations/0034_mcp_connections.up.sql`）。
- 选定方案：
  1. **静态注册表 + 环境变量凭据**：内置服务商的元数据（端点、授权/令牌端点、Issuer、scopes、文档链接）固定在代码里；OAuth App 的 `client_id`/`client_secret` 只从环境变量读取。注册表在装配层与配置合并后注入 `mcp.Service`。
  2. **固定端点、不做发现**：内置连接直接使用注册表中的授权/令牌端点。这避免了对不提供 RFC 9207 `iss` 的服务商（如 GitHub OAuth App 流程）无法授权的问题；回调只有在服务商返回 `iss` 时才校验，且必须等于注册表里的 Issuer（R-08）。自定义连接保持现有严格策略。
  3. **一键连接接口**：`POST /mcp/providers/:provider/connect` 在事务里创建或复用连接，然后走固定端点的 OAuth 流程并返回授权 URL；前端直接跳转。连接表新增 `provider` 列与部分唯一索引，保证每账号每服务商一条（R-02）。
  4. **凭据随连接加密保存**：创建时把环境变量里的 client id（明文列）与 secret（AEAD 加密列）复制进连接，与自定义连接共用现有存储和刷新逻辑；轮换环境变量只影响新连接，旧连接删掉重连即可换新（R-07）。
  5. **授权后自动收口**：OAuth 回调成功后前端对 provider 连接自动执行「刷新目录 + 启用」，失败时保留已授权状态并提示重试（R-04）。
  6. **内置服务用一张表**：内置服务商字段同构（名称、说明、配置状态、操作），设置页用语义表格呈现，按服务商分行；每账号是否已连接由前端用 `provider` 把 `/mcp/providers` 与 `/mcp/connections` 关联得出。已连接行提供「重新授权」与「管理」（定位到下方连接行），工具目录、启停、删除仍在现有连接列表中操作。
- 备选：
  - 运行时按 `provider` 动态读取环境变量：轮换即时生效，但要在令牌刷新路径里再传一份配置，且历史连接行为随环境变化，排查困难；不选。
  - 支持 DCR：可以省掉部署方预注册，但当前 `platform/oauth` 没有动态注册实现，且不少服务商并不支持；本版不选，保留扩展点。
  - 只做前端预填表单：用户仍要自己拿 client id/secret，不能满足「只需跳转授权」；不选。
  - 复用 `/mcp/connections` POST 加 `provider` 字段：可以，但「创建 + 发起授权」需要两步，回调后仍要手动刷新；独立 connect 接口把流程收敛为一次调用。

## 接口定义

| 需求 | 调用方与接口 | 请求与校验 | 响应、错误和兼容性 |
| --- | --- | --- | --- |
| R-01 | `GET /api/v1/mcp/providers`（登录态） | 无参数；MCP 未启用时按现有中间件返回 `MCP_DISABLED` | `{items: [{id, name, description, docs_url, auth_mode, configured}], oauth_available}`；无凭据字段；不含当前账号的连接状态（由前端关联 `/mcp/connections` 得出） |
| R-02、R-03 | `POST /api/v1/mcp/providers/:provider/connect`（登录态，要求有效会话，用于 OAuth state 绑定） | 路径参数必须是已注册 ID；可选 `{name}`（默认服务商名称，沿用 `connectionName` 限制）；服务商必须已配置且 MCP OAuth 可用 | `201`（新建）或 `200`（复用）返回 `{connection, authorization_url}`；未配置返回参数错误/`MCP_OAUTH_DISABLED`；并发唯一索引冲突转为复用读取 |
| R-05 | `PATCH /api/v1/mcp/connections/:id` | 现有 `UpdateInput`；`provider` 非空的连接只接受 `name`、`enabled` | 其他字段返回 `ErrInvalidOAuthConfig`/参数错误；自定义连接行为不变 |
| R-04、R-08 | `GET /api/v1/mcp/oauth/callback` | 现有回调；流程状态里新增 `pinned` 标记 | 成功后重定向到 `/settings/mcp?mcp_oauth=authorized`（设置子页落地后；否则 `/settings`）；失败重定向同理 |
| R-06 | 现有 MCP 接口 | 不变 | `provider` 字段为新增可选输出，旧客户端忽略 |

### 内置服务商与凭据配置（2026-12-13 按官方文档核实）

| 服务商 ID | MCP 端点 | 授权 / 令牌端点 | Issuer 与 RFC 9207 | 需要的环境变量 | 官方文档 | 备注 |
| --- | --- | --- | --- | --- | --- | --- |
| github | `https://api.githubcopilot.com/mcp/` | `https://github.com/login/oauth/authorize` / `https://github.com/login/oauth/access_token` | 无 MCP AS 元数据；`RequireIssuer=false`，`Issuer` 留空 | `MCP_GITHUB_CLIENT_ID`、`MCP_GITHUB_CLIENT_SECRET` | <https://docs.github.com/en/copilot/how-tos/provide-context/use-mcp-in-your-ide/set-up-the-github-mcp-server>、<https://github.com/github/github-mcp-server> | 必须自备 OAuth App；令牌端点用 `client_secret_post`；默认 scopes `repo read:org`；组织启用 Copilot MCP 策略时需放行该 OAuth App |
| notion | `https://mcp.notion.com/mcp` | `https://api.notion.com/v1/oauth/authorize` / `https://api.notion.com/v1/oauth/token` | 元数据 issuer `https://mcp.notion.com`；`RequireIssuer=false`，若回调带 `iss` 必须匹配 | `MCP_NOTION_CLIENT_ID`、`MCP_NOTION_CLIENT_SECRET` | <https://developers.notion.com/guides/mcp/mcp>、<https://developers.notion.com/docs/get-started-with-mcp> | Public integration 可复用预注册 client ID；令牌端点用 `client_secret_basic`；不传 scope，授权页选择可访问页面 |
| gitlab | `https://gitlab.com/api/v4/mcp` | `https://gitlab.com/oauth/authorize` / `https://gitlab.com/oauth/token` | 元数据 issuer `https://gitlab.com`，未声明 RFC 9207；`RequireIssuer=false` | `MCP_GITLAB_CLIENT_ID`、`MCP_GITLAB_CLIENT_SECRET` | <https://docs.gitlab.com/user/gitlab_duo/model_context_protocol/mcp_server/> | 预注册 OAuth application，scope `mcp`；仅 gitlab.com，Self-Managed 走自定义连接；令牌端点用 `client_secret_post` |
| asana | `https://mcp.asana.com/v2/mcp` | `https://app.asana.com/-/oauth_authorize` / `https://app.asana.com/-/oauth_token` | 元数据 issuer `https://app.asana.com`，未声明 RFC 9207；`RequireIssuer=false` | `MCP_ASANA_CLIENT_ID`、`MCP_ASANA_CLIENT_SECRET` | <https://developers.asana.com/docs/connecting-mcp-clients-to-asanas-v2-server> | 必须创建 MCP app；**不要传 scope**（传了会报 Invalid scope）；Manage distribution 选择 workspace；令牌端点用 `client_secret_post` |

- 统一回调地址：`https://<MindOS 域名>/api/v1/mcp/oauth/callback`（现有 `OAUTH_PUBLIC_ORIGIN` 派生）。
- 预注册入口：GitHub <https://github.com/settings/applications/new>；Notion <https://www.notion.so/my-integrations>（创建 public integration）；GitLab 群组 `Settings > Applications`（或 <https://gitlab.com/-/user_settings/applications>）；Asana <https://app.asana.com/0/my-apps>。
- 未收录：Linear、Sentry、Cloudflare、Figma、Atlassian、Stripe 的接入首选 DCR，当前后端未实现，文档也未给出可依赖的预注册步骤；Slack 必须预注册但用户令牌在 `authed_user.access_token` 且要求硬编码 app ID，需要专用令牌适配。以上均可通过自定义连接或后续 DCR 支持接入。
- 环境变量命名规则：`MCP_<PROVIDER_ID 大写>_CLIENT_ID` / `MCP_<PROVIDER_ID 大写>_CLIENT_SECRET`。两项缺一视为未配置（不阻止启动）。

## 数据模型

- 迁移（下一个空号；当前最新为 `0040`，若与对话 trace 规格并行，按实际落库顺序取号）：
  - 正向：
    ```sql
    ALTER TABLE mcp_connections ADD COLUMN provider text NOT NULL DEFAULT '';
    CREATE UNIQUE INDEX mcp_connections_owner_provider_idx
      ON mcp_connections (owner_id, provider) WHERE provider <> '';
    COMMENT ON COLUMN mcp_connections.provider IS '内置服务商标识，空字符串表示用户自定义连接；同一账号每个服务商最多一条。';
    ```
  - 回滚：先删索引，再删列。
  - 旧行默认空字符串，不视为冲突。
- Go：`connection.Provider string`；`ConnectionView.Provider string`（`json:"provider,omitempty"`）；`CreateInput` 不暴露 provider（只能走 connect 接口）。
- 唯一性：数据库部分唯一索引兜底；服务层在事务内先 `SELECT ... FOR UPDATE` 按 `(owner_id, provider)` 查重，冲突时复用。

## 核心流程

1. 装配：`config` 读取各内置服务商的 `client_id`/`client_secret`；`cmd/server` 把凭据合并进 `mcp.BuiltinProviders(...)` 并注入 `Service`。
2. 列表：Handler 返回静态元数据 + `configured`（凭据齐全 && 端点为公网 HTTPS）。不访问网络。
3. 连接：
   - 校验 provider、凭据与会话；在事务里按 `(owner_id, provider)` 查询；不存在则插入连接（名称默认服务商名、端点固定、`auth_mode=oauth`、client id 明文、secret 加密、`version=1`）。
   - 用注册表的固定端点构造 `oauth.Provider`（`RequireIssuer` 由注册表声明），生成 PKCE verifier，把 `{connection_id, version, endpoint, redirect_uri, provider, verifier, pinned}` 存入一次性 state。
   - 返回 `authorization_url`。
4. 回调：现有 `CompleteOAuth` 校验 state 与版本；`pinned` 流程跳过动态发现，`iss` 出现时必须匹配注册表 Issuer；交换令牌并保存 grant。
5. 前端收口：回到 `/settings/mcp?mcp_oauth=authorized`，查询 provider 连接；对 `oauth_status=authorized` 且未启用/无目录的连接依次调用 `Refresh` 与 `PATCH {enabled:true}`，成功后提示；失败保留已授权状态并提示「测试并刷新」。
6. 前端呈现：内置服务区是一张语义表格，三列为「服务商（名称 + 说明 + 文档链接）」「状态」「操作」。
   - 状态：`未配置`（部署方无凭据）、`可连接`（已配置且本账号无连接）、`待授权`、`已授权`；后两者由 `connection.provider === provider.id` 关联得出。
   - 操作：未配置只显示官方文档链接；可连接显示「连接」（调用 connect 后跳转授权 URL）；待授权显示「授权」；已授权显示「重新授权」与「管理」。
   - 「管理」是页内锚点，定位到下方连接列表中对应的 `provider` 连接行；目录、启停、删除与工具策略继续在那里操作。
   - 窄屏下单元格允许换行、操作按钮可折行，不使用横向滚动；自定义连接列表结构不变。
7. 编辑：provider 连接的表单只展示只读的服务商信息与名称；启用开关沿用列表中的 Switch。

## 异常路径

| 场景 | 预期状态和保护 | 恢复或终止策略 | 验证方式 |
| --- | --- | --- | --- |
| 服务商未配置 / MCP OAuth 未启用 | 不创建连接；返回可读错误 | 部署方补配置后重试；自定义连接不受影响 | Handler/服务测试 |
| 并发 connect | 唯一索引冲突 | 捕获冲突后重新读取并复用已有连接，继续授权 | 并发测试 |
| OAuth 授权被拒 / 令牌交换失败 | 连接保留但未授权、未启用 | 用户点「重新授权」 | 回调分支测试 |
| 回调缺 `iss`（pinned 且声明不要求） | 允许完成 | — | 流程测试 |
| 回调 `iss` 与注册表不符 | 拒绝，连接保持未授权 | 重新授权 | 流程测试 |
| 授权后刷新目录失败 | 连接 `authorized` 但 `enabled=false`，不进入对话装配 | 前端提示重试；用户可手动「测试并刷新」 | 前端测试、服务失败注入 |
| 环境变量轮换 | 旧连接继续用已存凭据；新连接用新凭据 | 需要换凭据时删除后重连 | 配置/服务测试；文档说明 |
| 删除 / 解除授权 | 与自定义连接相同；删除后同服务商可重新连接 | — | 现有测试回归 |

## 对现有模块的影响

- `backend/internal/config`：`MCPConfig` 增加各服务商凭据；`.env.example` 与 README 环境变量表同步。
- `backend/internal/mcp`：新增 provider 注册表与 connect 接口；`connection`/`ConnectionView`/`Create`/`Update`/`BeginOAuth`/`CompleteOAuth` 分支调整；自定义连接路径保持不变。
- `backend/internal/router`：新增两条路由（providers 列表、connect）。
- 前端：`api/mcp.ts`、`api/types.ts`、设置页 MCP 区域（含子页改造后的 `/settings/mcp`，新增内置服务表格与按 `provider` 关联连接）、连接编辑弹窗；自定义连接列表保持不变。
- 保持不变：工具目录、逐工具授权、审批、写入回执、租约与限流、`owner_id` 隔离。
- 回归：现有 MCP 单元/集成测试全量通过；新增 pinned OAuth 与 provider 唯一性测试；迁移评论验收。

## 待确认问题

- TODO：v1 内置清单为 GitHub、Notion、GitLab、Asana（理由见上表）；部署方是否只需要其中一部分、或需要把 Slack 一并做专用令牌适配，待确认。
- TODO：是否在「未配置任何内置服务商」时向普通用户展示部署方说明，还是只显示单项不可用状态。
