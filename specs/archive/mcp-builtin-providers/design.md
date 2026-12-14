# 内置常见 MCP 服务商：设计

Status: Draft

需求入口：[requirements.md](requirements.md)。在对应章节注明需求编号；不适用的章节写明原因。

## 方案与取舍

- 现状：
  - 连接由用户填写端点与 OAuth 客户端信息（`frontend/src/pages/settings/mcp-connection-dialog.tsx`）；后端 `Create` 校验 `OAuthClientID`/`OAuthClientSecret` 并把密钥加密存入连接（`backend/internal/mcp/service.go:123-170`）。
  - OAuth 授权使用 `DiscoverMCP` 动态发现，并要求授权响应包含 RFC 9207 `iss`（`backend/internal/mcp/oauth.go:188-194`；错误文案见 `oauth_handler.go:27`）。每次授权、令牌刷新都要对 MCP 端点做实时发现。
  - 连接表没有「来源服务商」概念；同一账号可建任意多条同类连接（`backend/migrations/0034_mcp_connections.up.sql`）。
- 选定方案（需求方已明确：服务商元数据与凭据都存数据库，部署方直接管理数据库，新增服务商不重新发布、不重启）：
  1. **服务商目录存数据库表 `mcp_providers`**：元数据（端点、授权/令牌端点、Issuer、scopes、文档链接、启停、排序）与 OAuth App 的 `client_id`/`client_secret` 都落库，client secret 用现有 AEAD cipher 加密。服务端每次请求从数据库读取，不缓存到进程配置；新增、修改、启停、轮换凭据都通过运维命令完成，立即生效，不需要改代码、发版或重启（R-07、NFR-05）。
  2. **运维命令 `cmd/mcp-provider`**：子命令 `list` / `set <slug>` / `enable <slug>` / `disable <slug>` / `delete <slug>`（别名 `rm`）。命令复用 `config.Load()` 读取的数据库连接与 `chatmodel.LoadMasterKey` 主密钥，**不连接业务服务进程**，直接读写 `mcp_providers` 并原地加密/解密 client secret——解密只在服务器内存中进行，绝不输出明文（NFR-01、NFR-02）。不需要引入管理员角色或网页后台（部署方本来就把控数据库）。`enable`/`disable` 只是 `UPDATE enabled` 的便捷封装，不构成硬门槛：部署方直接用 psql 改 `mcp_providers`（改元数据、置 `enabled=true`、甚至 INSERT 新服务商行）服务端同样立即生效、无需重启。唯一绕不开命令的是 `client_secret_cipher` 必须为 AEAD 密文，不能手写明文，因此 secret 建议经 `set` 写入（见「凭据复制与 AAD」）。
  3. **固定端点、不做动态发现**：内置连接直接使用数据表中的授权/令牌端点，不调用 `DiscoverMCP`（原本对 GitHub 这类无 MCP AS 元数据的服务商就无法授权）。`begin/complete` 从数据表构造 `oauth.Provider`；令牌**刷新**沿用连接内已保存的 `grant.Provider`（与自定义连接一致，不需要再查服务商行）。GitHub 的 OAuth App 文档只列出 `code`/`state`，但实测回调还会携带 RFC 9207 `iss=https://github.com/login/oauth`（2026-12-14 从浏览器回调 URL 捕获），因此种子 issuer 必须填该值；`require_issuer=false` 只表示允许省略 `iss`，出现时仍必须匹配（R-08）。自定义连接保持现有严格发现策略。
  4. **一键连接接口**：`POST /api/v1/mcp/providers/:provider/connect` 在事务里创建或复用连接，然后走固定端点的 OAuth 流程并返回授权 URL；前端直接跳转。连接表新增 `provider` 列与部分唯一索引，保证每账号每服务商一条（R-02）。
  5. **凭据随连接加密保存，轮换对历史连接无副作用**：connect 时把数据表里的 client id（明文列）与 secret（AEAD 加密列）复制进连接，与自定义连接共用现有存储、grant 和刷新逻辑。部署方轮换数据表里的 client secret 只影响新建连接；已有连接继续用创建时加密保存的旧凭据，用户重新授权后换新（R-07、R-06）。
  6. **授权后自动收口**：OAuth 回调成功后前端对 provider 连接自动执行「测试并刷新目录 + 启用」，失败时保留已授权状态并提示重试（R-04）。
  7. **内置服务用一组卡片**：内置服务商字段同构（名称、说明、配置状态、操作），设置页用响应式卡片网格呈现，按服务商分卡；是否已连接由前端用 `provider` 把 `/mcp/providers` 与 `/mcp/connections` 关联得出。已连接卡片提供「重新授权」「测试并刷新」「管理」和启用开关；下方自定义连接列表默认过滤内置连接，点「管理」时按需展开对应连接行，工具目录、编辑、解除授权与删除复用现有连接行（R-09）。
  8. **放宽 `mcp_connections` 的 OAuth 检查约束**：迁移 `0037` 的 `mcp_oauth_credentials` 要求 `auth_mode='oauth'` 时 `oauth_secret_cipher IS NULL OR oauth_issuer <> ''`。GitHub 没有 Issuer 但必须存 client secret，会违反该约束，需要同时调整（见「数据模型」回滚与兼容性）。
- 备选：
  - 运行时按 `provider` 动态读取环境变量 / 静态注册表：新增服务商要改代码发版或改 `.env` 重启，运营成本不可接受，被需求方否决；不选。
  - 支持 DCR（动态客户端注册）：可省掉部署方预注册，但 `platform/oauth` 没有动态注册实现，且不少服务商并不支持（Linear/Sentry/Cloudflare/Figma/Atlassian/Stripe 触达 MCP 首选 DCR，v1 不收录）；不选，保留扩展点。
  - 管理员网页后台管理服务商：需求方明确「数据库都在我这里，只有我能改」，网页后台要引入管理员身份与鉴权，超出本版范围；不选，运维命令已满足「不加代码、不重启」。
  - 只做前端预填表单：用户仍要自己拿 client id/secret，不能满足「只需跳转授权」；不选。
  - 复用 `/mcp/connections` POST 加 `provider` 字段：可以，但「创建 + 发起授权」需要两步，回调后仍要手动刷新；独立 connect 接口把流程收敛为一次调用。

## 接口定义

| 需求 | 调用方与接口 | 请求与校验 | 响应、错误和兼容性 |
| --- | --- | --- | --- |
| R-01 | `GET /api/v1/mcp/providers`（登录态） | 无参数；MCP 未启用时按现有中间件返回 `MCP_DISABLED` | `{items: [{id, slug, name, description, docs_url, auth_mode, enabled, configured}], oauth_available}`；无凭据字段；不含当前账号的连接状态（由前端关联 `/mcp/connections` 得出）。服务端每次读表，`enabled`/`configured` 为实时值 |
| R-02、R-03 | `POST /api/v1/mcp/providers/:provider/connect`（登录态，要求有效会话，用于 OAuth state 绑定） | 路径参数必须是数据表中已存在的 slug；可选 `{name}`（默认服务商名称，沿用 `connectionName` 限制）；服务商必须 `enabled` 且凭据齐全、且 MCP OAuth 可用 | `201`（新建）或 `200`（复用）返回 `{connection, authorization_url}`；未配置或已停用返回参数错误/`MCP_OAUTH_DISABLED`；并发唯一索引冲突转为复用读取 |
| R-05 | `PATCH /api/v1/mcp/connections/:id` | 现有 `UpdateInput`；`provider` 非空的连接只接受 `name`、`enabled` | 其他字段返回 `ErrInvalidOAuthConfig`/参数错误；自定义连接行为不变 |
| R-04、R-08 | `GET /api/v1/mcp/oauth/callback` | 沿用部署的固定回调 URL；一次性 state 记录固定端点及服务商配置摘要 | 内置授权成功重定向到 `/settings/mcp?mcp_oauth=authorized&mcp_connection_id=<id>`；失败不返回连接 ID；自定义连接沿用原跳转 |
| R-06 | 现有 MCP 接口 | 不变 | `provider` 字段为新增可选输出，旧客户端忽略 |

### 内置服务商种子数据（v1，2026-12-13 按官方文档核实）

| slug | 名称 | MCP 端点 | 授权 / 令牌端点 | Issuer 与 RFC 9207 | 需要的凭据 | 官方文档 | 备注 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| github | GitHub | `https://api.githubcopilot.com/mcp/` | `https://github.com/login/oauth/authorize` / `https://github.com/login/oauth/access_token` | 无 MCP AS 元数据；回调带 `iss=https://github.com/login/oauth`（实测，文档未列出）；种子 `issuer=https://github.com/login/oauth`，`require_issuer=false` | 部署方 OAuth App 的 `client_id` / `client_secret` | <https://docs.github.com/en/copilot/how-tos/provide-context/use-mcp-in-your-ide/set-up-the-github-mcp-server>、<https://github.com/github/github-mcp-server> | 必须自备 OAuth App；scopes 固定为 `repo read:org`；令牌端点用 `client_secret_post`；组织启用 Copilot MCP 策略时需放行该 OAuth App |
| notion | Notion | `https://mcp.notion.com/mcp` | `https://api.notion.com/v1/oauth/authorize` / `https://api.notion.com/v1/oauth/token` | 元数据 issuer `https://mcp.notion.com`；`require_issuer=false`，若回调带 `iss` 必须匹配 | Public integration 的 `client_id` / `client_secret` | <https://developers.notion.com/guides/mcp/mcp>、<https://developers.notion.com/docs/get-started-with-mcp> | 官方文档明确支持复用预注册 client ID；令牌端点用 `client_secret_basic`；不传 scope，授权页选择可访问页面 |
| gitlab | GitLab | `https://gitlab.com/api/v4/mcp` | `https://gitlab.com/oauth/authorize` / `https://gitlab.com/oauth/token` | 元数据 issuer `https://gitlab.com`，未声明 RFC 9207；`require_issuer=false` | OAuth application 的 `client_id` / `client_secret` | <https://docs.gitlab.com/user/gitlab_duo/model_context_protocol/mcp_server/> | 预注册 OAuth application，scope `mcp`；仅 gitlab.com，Self-Managed 走自定义连接；令牌端点用 `client_secret_post` |
| asana | Asana | `https://mcp.asana.com/v2/mcp` | `https://app.asana.com/-/oauth_authorize` / `https://app.asana.com/-/oauth_token` | 元数据 issuer `https://app.asana.com`，未声明 RFC 9207；`require_issuer=false` | MCP app 的 `client_id` / `client_secret` | <https://developers.asana.com/docs/connecting-mcp-clients-to-asanas-v2-server> | 必须创建 MCP app；**不要传 scope**（传了会报 Invalid scope）；Manage distribution 选择 workspace；令牌端点用 `client_secret_post` |

- 统一回调地址：`https://<MindOS 域名>/api/v1/mcp/oauth/callback`（现有 `OAUTH_PUBLIC_ORIGIN` 派生）。
- 预注册入口：GitHub <https://github.com/settings/applications/new>；Notion <https://www.notion.so/my-integrations>（创建 public integration）；GitLab 群组 `Settings > Applications`（或 <https://gitlab.com/-/user_settings/applications>）；Asana <https://app.asana.com/0/my-apps>。
- 未收录：Linear、Sentry、Cloudflare、Figma、Atlassian、Stripe 的接入首选 DCR，当前后端未实现，文档也未给出可依赖的预注册步骤；Slack 必须预注册但用户令牌在 `authed_user.access_token` 且要求硬编码 app ID，需要专用令牌适配。以上均可通过自定义连接或后续 DCR 支持接入。
- 迁移只种入上述四条的元数据（`client_id`/`client_secret` 为空），跑完迁移后由部署方用 `mcp-provider set` 补凭据并 `enable`。数据表对普通用户只经只读接口暴露元数据与 `enabled/configured`，永不返回凭据。

## 数据模型

- 迁移（下一个空号：`0042`，`0041` 为对话 trace 规格占用）：
  - 正向：
    ```sql
    CREATE TABLE mcp_providers (
        id                     bigserial   PRIMARY KEY,
        slug                    text        NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND octet_length(slug) <= 64),
        name                    text        NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 200),
        description             text        NOT NULL DEFAULT '' CHECK (octet_length(description) <= 1024),
        docs_url                text        NOT NULL DEFAULT '' CHECK (octet_length(docs_url) <= 2048),
        auth_mode               text        NOT NULL DEFAULT 'oauth' CHECK (auth_mode IN ('oauth')),
        endpoint                text        NOT NULL CHECK (octet_length(endpoint) BETWEEN 1 AND 2048),
        authorization_endpoint  text        NOT NULL CHECK (octet_length(authorization_endpoint) BETWEEN 1 AND 2048),
        token_endpoint          text        NOT NULL CHECK (octet_length(token_endpoint) BETWEEN 1 AND 2048),
        token_auth_methods      text        NOT NULL DEFAULT '' CHECK (octet_length(token_auth_methods) <= 256),
        scopes                  text        NOT NULL DEFAULT '',
        issuer                  text        NOT NULL DEFAULT '' CHECK (octet_length(issuer) <= 2048),
        require_issuer          boolean     NOT NULL DEFAULT false,
        client_id               text        NOT NULL DEFAULT '' CHECK (octet_length(client_id) <= 2048),
        client_secret_cipher    bytea,
        enabled                 boolean     NOT NULL DEFAULT false,
        sort_order              integer     NOT NULL DEFAULT 0,
        created_at              timestamptz NOT NULL DEFAULT now(),
        updated_at              timestamptz NOT NULL DEFAULT now(),
        CHECK (auth_mode = 'oauth' AND (client_secret_cipher IS NULL OR (client_id <> '' AND client_secret_cipher <> ''))),
        CHECK ((client_id = '') = (client_secret_cipher IS NULL))
    );
    COMMENT ON TABLE  mcp_providers      IS '部署方可无重启变更的内置 MCP 服务商目录与 OAuth 凭据；凭据加密，仅部署方通过运维命令读写。';
    COMMENT ON COLUMN mcp_providers.slug IS '全局唯一的服务商标识，用于 connect 路由与连接表关联；无语义含义。';
    COMMENT ON COLUMN mcp_providers.name IS '用户可见服务商名称。';
    COMMENT ON COLUMN mcp_providers.description IS '设置页表格里展示的一句话说明。';
    COMMENT ON COLUMN mcp_providers.docs_url IS '官方接入/MCP 文档地址，未配置时作为用户跳转入口；空字符串表示无。';
    COMMENT ON COLUMN mcp_providers.auth_mode IS '连接采用的鉴权方式，本版固定为 oauth。';
    COMMENT ON COLUMN mcp_providers.endpoint IS 'MCP 服务端点，仅接受公网 HTTPS。';
    COMMENT ON COLUMN mcp_providers.authorization_endpoint IS '固定 OAuth 授权端点，pinned 流程不动态发现。';
    COMMENT ON COLUMN mcp_providers.token_endpoint IS '固定 OAuth 令牌端点，pinned 流程不动态发现。';
    COMMENT ON COLUMN mcp_providers.token_auth_methods IS '令牌端点支持的可选客户端鉴权方法列表，取 client_secret_post/basic/none，逗号分隔；空表示由凭据自动决定。';
    COMMENT ON COLUMN mcp_providers.scopes IS '授权申请的 scopes，空格分隔；Asana 等要求空传的服务商留空。';
    COMMENT ON COLUMN mcp_providers.issuer IS '授权服务 Issuer；回调携带 iss 时必须与此值匹配，GitHub 为 https://github.com/login/oauth。';
    COMMENT ON COLUMN mcp_providers.require_issuer IS '回调是否必须携带并匹配 issuer（RFC 9207）；false 表示允许省略，但出现时仍须匹配。';
    COMMENT ON COLUMN mcp_providers.client_id IS '部署方 OAuth App 的 client id（明文存，非密钥）。';
    COMMENT ON COLUMN mcp_providers.client_secret_cipher IS '部署方 OAuth App 的 client secret，AEAD 加密；永不回显。';
    COMMENT ON COLUMN mcp_providers.enabled IS '服务商是否对用户可连接；未配置或已停用时不提供 connect。';
    COMMENT ON COLUMN mcp_providers.sort_order IS '设置页表格内的展示顺序。';

    ALTER TABLE mcp_connections ADD COLUMN provider bigint REFERENCES mcp_providers (id) ON DELETE RESTRICT;
    CREATE UNIQUE INDEX mcp_connections_owner_provider_idx ON mcp_connections (owner_id, provider) WHERE provider IS NOT NULL;
    COMMENT ON COLUMN mcp_connections.provider IS '内置服务商 ID，NULL 表示用户自定义连接；同一账号每个服务商最多一条。';

    ALTER TABLE mcp_connections DROP CONSTRAINT mcp_oauth_credentials;
    ALTER TABLE mcp_connections ADD CONSTRAINT mcp_oauth_credentials CHECK (
        (auth_mode = 'bearer' AND oauth_client_id = '' AND oauth_issuer = '' AND oauth_secret_cipher IS NULL
            AND oauth_grant_cipher IS NULL AND oauth_refresh_until IS NULL)
        OR (auth_mode = 'oauth' AND oauth_client_id <> '' AND bearer_cipher IS NULL AND (
                (provider IS NULL AND (oauth_secret_cipher IS NULL OR oauth_issuer <> ''))
                OR (provider IS NOT NULL AND (oauth_secret_cipher IS NULL OR oauth_grant_cipher IS NOT NULL OR NOT enabled))
            )
            AND (oauth_grant_cipher IS NOT NULL OR NOT enabled))
    );
    -- 解释：provider 连接允许「有 client secret 但无 issuer / 无动态发现 issuer」的形态（GitHub）。
    -- 自定义连接（provider IS NULL）沿用 0037 原约束：有 secret 时必须给出 issuer，
    -- secret 为空时允许 issuer 为空——这是自定义连接创建后尚未填全凭据的合法中间态，
    -- 收紧它会破坏现有创建路径并让 INSERT 报错（而非服务层的 ErrInvalidOAuthConfig）。
    -- 任何 oauth 连接无 grant 时必须未启用。
    ```
  - 回滚（`0042.down.sql`）：恢复原 `mcp_oauth_credentials` 约束 → 删除连接列/索引 → DROP TABLE。
- Go：
  - 新增 `mcp/provider.go`：`Provider`（带 `ID`、`Slug` 等与数据表字段对齐的 GORM 行结构与 `ProviderView`），`Service.LoadProviders(ctx)`（读 `mcp_providers`，未开启或空表返回 `[]`），`resolveProvider(tx, slug)`。
  - `connection.Provider *int64`（GORM 列 `provider`）；`ConnectionView.Provider *int64`（`json:"provider,omitempty"`）。
  - `CreateInput`/`UpdateInput` 不暴露 provider；连接只能走 connect 接口创建。
  - `cmd/mcp-provider`：复用 `config.Load()`、`platform.NewPostgres`/`sql.Open("pgx", cfg.DB.DSN())` 与 `chatmodel.LoadMasterKey`，包 `internal/providercli` 负责参数、校验与 SQL，输出行化结果。子命令参数用标准库 `flag`（子命令级 FlagSet）；不引入 seed 子命令——初始服务商元数据由迁移 `0042` 种入，`set` 只补凭据/改字段，`enable` 只置 `enabled`。
- 唯一性：事务内先按 `(owner_id, provider)` 锁定并查重；不存在时使用匹配部分唯一索引的 `INSERT ... ON CONFLICT DO NOTHING`。并发插入未命中时下一条语句重读胜出行，不在已中止的 PostgreSQL 事务内继续查询。

## 核心流程

1. 迁移后：`mcp_providers` 已种入四行元数据，`client_id`/`client_secret_cipher` 皆空、`enabled=false`。
2. 部署方配置：`go run ./cmd/mcp-provider set github --client-id=... --client-secret=...`（交互式/flag），命令用主密钥原地加密 secret 写入；`enable github` 生效。服务端无需重启——后续每次请求重新读表（R-01、R-07）。`enabled` 只是表中的一列；直接 `UPDATE mcp_providers SET enabled = true` 效果相同。若 `client_secret_cipher` 为 NULL/空但 `client_id` 非空或漏改，`configured` 会算为 false 并在前端显示「部署方未配置」，所以手改时三件事要一致：`client_id` 非空、`client_secret_cipher` 存的是套用主密钥的密文、`enabled` 为 true。
3. 列表：Handler 读表，按 `sort_order,id` 排序，动态计算 `configured = enabled && client_id != '' && client_secret_cipher != NULL && 三端点为公网 HTTPS` 后返回。不访问网络。停用/未配置行照常返回（前端据此展示 S-03）。
4. 连接（connect）：
   - 校验 slug、服务商已 `enabled` 且凭据齐全、会话；在事务里按 `(owner_id, provider)` 查询；不存在则插入连接（名称默认服务商名、端点固定为 `endpoint`、`auth_mode=oauth`、`provider`=服务商 ID、`oauth_client_id`=行内 client id）。client secret 不直接复制密文，而是按「凭据复制与 AAD」一节解密后按连接 AAD 重新加密写入（连接内已有行安全语义，服务商与连接不得共享同一密文）。
   - 用行内固定端点构造 `oauth.Provider`（`RequireIssuer`= 行 `require_issuer`，`TokenAuthMethods` 来自行 `token_auth_methods` 逗号拆分），生成 PKCE verifier，把连接 ID、版本、原端点、回调地址、固定授权配置，以及服务商 ID 和 OAuth 配置摘要存入绑定账号与会话的一次性 state。摘要包含凭据密文及影响授权的字段，不依赖直接改库时可能不更新的 `updated_at`。
   - `oauth.AuthorizationURL` 会随资源附加 RFC 9728 `resource=<endpoint>` 参数：自定义连接依赖它，pinned provider 需在实现时确认四个服务商是否容忍该参数（容忍则保留，如 GitHub 标准 OAuth 会忽略未知参数则保留；若实现时发现某家拒绝，则对 pinned 流程禁用 `Resource`）。
   - 返回 `authorization_url`。
5. 回调：校验 state、会话、连接版本和服务商配置摘要；内置流程不做动态发现，`iss` 出现时必须匹配行 issuer，`require_issuer=false` 时允许省略。重新授权使用目录中的当前配置，但只有换令牌成功且提交时配置仍匹配，才在同一事务中更新连接快照和 grant、清除旧目录并停用等待刷新。失败保留原凭据和授权状态；已有连接的令牌续期仍使用连接凭据和 grant.Provider。
6. 前端收口：内置授权成功回到 `/settings/mcp?mcp_oauth=authorized&mcp_connection_id=<id>`。回调 ID 只用于定位，不作为写入授权：前端一次性消费本标签页发起授权时记录的连接 ID 和版本，确认当前账号的内置连接已获得新授权后，才对该连接依次调用 `Refresh` 与 `PATCH {enabled:true}`。刷新失败保留已授权、未启用状态并提示「测试并刷新」；没有匹配发起记录时可手动刷新和启用。自定义连接仍只提示授权结果。
7. 前端呈现：内置服务区是卡片列表，每个服务商一张卡片，卡片包含名称、说明、文档链接、状态和操作。
   - 状态：`部署方未配置`（`enabled=false` 或凭据不全）、`可连接`（已配置且本账号无连接）、`待授权`、`已授权`；后两者由 `connection.provider === provider.id` 关联得出。
   - 操作：未配置只显示官方文档链接；可连接显示「连接」（调用 connect 后跳转授权 URL）；待授权显示「授权」；已授权显示「重新授权」「测试并刷新」、启用开关与「管理」。
   - 下方「自定义连接」列表只展示 `provider` 为空的连接；内置服务商连接默认不重复出现。点「管理」后通过 `mcp_manage=<connectionID>` 按需展开对应连接行，目录、编辑、解除授权、删除与工具策略继续复用该行；再次点「收起」移除参数。
   - 卡片使用响应式网格：窄屏单列，较宽时两列；操作按钮可折行，不使用横向滚动。自定义连接列表结构不变。
8. 编辑：provider 连接的表单只展示只读的服务商信息与名称；启用开关沿用列表中的 Switch。

### 凭据复制与 AAD

连接内 `oauth_secret_cipher` 沿用 `oauthAAD(c, "secret") = mindos:mcp-oauth:secret:{ownerID}:{connectionID}`。connect 时把服务商行的 `client_secret_cipher`（AAD = `mindos:mcp-provider:secret:{providerId}`）解密后按连接 AAD 重新加密写入连接。服务商轮换 secret 不会直接改动已创建连接；重新授权成功时才按连接 AAD 保存新凭据。命令行的 set/read 用服务商 AAD 加解密。

## 异常路径

| 场景 | 预期状态和保护 | 恢复或终止策略 | 验证方式 |
| --- | --- | --- | --- |
| 服务商停用 / 凭据不全 / MCP OAuth 未启用 | 不创建连接；返回可读错误 | 部署方 `mcp-provider set|enable` 后重试；自定义连接不受影响 | Handler/服务测试 |
| 并发 connect | 部分唯一索引只允许一条连接 | 插入使用 `ON CONFLICT DO NOTHING`，失败竞争方重新读取并复用胜出行 | 并发测试 |
| OAuth 授权被拒 / 令牌交换失败 | 连接保留但未授权、未启用 | 用户点「重新授权」 | 回调分支测试 |
| 回调 `require_issuer=true` 且缺 `iss` / `iss` 不匹配 | 拒绝，连接保持未授权 | 重新授权 | 流程测试 |
| 回调 `require_issuer=false` 缺 `iss` | 允许完成（pinned 豁免，GitHub 场景） | — | 流程测试 |
| 授权后刷新目录失败 | 连接已授权但 `enabled=false`，不进入对话装配 | 前端提示重试；用户可手动「测试并刷新」 | 前端测试、服务失败注入 |
| 部署方轮换 client secret | 旧连接继续用已存凭据；新连接用新值。若授权开始后配置变更，拒绝提交该次回调 | 用户重新授权成功后切换为新凭据，或删除重连 | 服务测试；CLI 文档说明 |
| 删除服务商 / 停用 | 被连接引用的服务商删除被 `RESTRICT` 拒绝（提示先停用/清理连接）；停用后不可 connect，已有连接可继续用直到删除 | 部署方先停用并通知用户清理 | CLI/服务测试 |
| 命令误写非 HTTPS 或内网端点 | `set` 拒绝（复用 `NormalizeEndpoint`/`httpsURL` 语义） | 部署方改参数重试 | CLI 测试 |
| secret 解密失败（主密钥轮换） | connect/OAuth 报凭据不可用，不崩 | 部署方重新 `set` | 命令诊断输出；错误路径 |

## 对现有模块的影响

- `backend/cmd/mcp-provider`（新增）：管理 `mcp_providers` 的运维命令；`go run ./cmd/mcp-provider list` 不触发业务服务。
- `backend/internal/mcp`：新增 `provider.go`（行模型、视图、Load/resolve）、`providers_connect.go`（connect/create-or-reuse）、pinned OAuth 分支；`config` / `MCPConfig.Enabled` 不变；自定义连接路径保持不变。
- `backend/internal/router`：新增两条路由（providers 列表、connect）。
- `backend/internal/config`：无新增配置项（服务商不再走环境变量）。
- `backend/internal/platform/oauth`：不改；pinned Provider 由 mcp 包构造行布局，`oauth.AuthorizationURL`/`Exchange`/`Refresh` 已接受任意 Provider。
- 前端：`api/mcp.ts`、`api/types.ts`、设置页 MCP 区域（含 `/settings/mcp` 子页，新增内置服务卡片与按 `provider` 关联连接）、连接编辑弹窗；自定义连接列表过滤掉内置服务商连接，管理入口按需展开。
- 保持不变：工具目录、逐工具授权、审批、写入回执、租约与限流、`owner_id` 隔离。
- 回归：现有 MCP 单元/集成测试全量通过；新增 pinned OAuth、provider 唯一性、约束放宽与 `TestSchemaCommentsIntegration` 通过。

## 待确认问题

- （已定案）v1 内置清单为 GitHub、Notion、GitLab、Asana（理由见上表种子数据段）；Slack 不收录——token 响应把用户令牌放在 `authed_user.access_token`，需要专门代码适配，继续由自定义连接或后续版本支持。