# 内置常见 MCP 服务商：需求

Status: Implemented

## 背景与目标

当前 MCP 连接要求用户自己填写公网端点、OAuth 客户端 ID、可选的客户端密钥和 Issuer（`frontend/src/pages/settings/mcp-connection-dialog.tsx`；后端校验见 `backend/internal/mcp/service.go` 的 `Create`/`validOAuthConfig`）。这适合自建或冷门服务，但对 GitHub 这类常见服务，普通用户既不知道端点，也拿不到该部署的 OAuth App 凭据，等于不可用。

服务商元数据如果写在代码或环境变量里，新增一家就要改代码发版或改 `.env` 重启，运营成本不可接受。因此本功能把服务商目录与 OAuth App 凭据都存进数据库：部署方（项目所有者）通过运维命令维护，服务端按请求读取数据库，新增或轮换服务商不需要重新部署或重启。

目标：登录用户在设置页看到内置服务商表格，点「连接」并在服务商页面授权后即可使用工具，无需了解端点与 OAuth 细节；冷门服务继续走现有自定义连接。

## 范围与非目标

- 范围：
  - 新增 `mcp_providers` 表，保存服务商元数据、启停状态与加密后的 OAuth 客户端凭据；迁移种入 GitHub、Notion、GitLab.com、Asana 四条元数据（不含凭据）。
  - 新增运维命令 `cmd/mcp-provider`：列出、写入/更新、启用/停用、删除服务商；写入时校验端点并加密 client secret。服务每次从数据库读取，不缓存到进程配置，不需要重启。
  - 新增接口：列出内置服务商（含本部署是否已配置）；一键连接（创建或复用连接并返回授权 URL）。
  - `mcp_connections` 增加可空的 `provider` 列、外键与 `(owner_id, provider)` 部分唯一索引：同一账号每个内置服务商最多一条连接。
  - OAuth 流程：内置服务商使用数据库中的固定端点，不再做动态发现；对不返回 `iss` 的服务商按记录中的策略豁免 RFC 9207 校验（安全取舍见设计）。
  - 前端 MCP 设置页新增「内置服务」表格（列：服务商、状态、操作）；已配置的显示「连接」/「重新授权」，未配置的显示「部署方未配置」与官方文档链接；授权回调后自动刷新工具目录并启用连接。自定义连接仍使用下方现有列表。
  - 内置连接不允许改端点、鉴权方式或客户端凭据；删除、解除授权、启用/停用、工具授权策略与自定义连接一致。
  - 文档：README（运维命令与环境要求）、`.env.example`（说明服务商凭据不再走环境变量）、架构与开发记录。
- 非目标：
  - 不做服务商管理的网页后台，也不引入管理员角色；管理入口是部署方在服务器上执行的运维命令（数据库本身也只由部署方掌控）。
  - 不支持动态客户端注册（DCR）。本版只收录允许部署方预注册 OAuth App 的服务商；需要 DCR 的服务商留待后续。
  - 不为同一服务商支持多个账号连接（每个账号每个服务商一条）；不提供每个用户自填客户端凭据的预置入口。
  - 不把服务商目录开放给普通用户编辑或新增。
  - 不改变自定义 Bearer/OAuth 连接的创建与编辑流程。
  - 不在用户未点击的情况下自动创建连接或发起授权。
  - 不承诺零代码支持特殊令牌形态；例如 Slack 的用户令牌位于 `authed_user.access_token`，需要专门的代码适配，本版不收录。

## 内置服务商清单（v1，2026-12-13 按官方文档核实）

| ID | 名称 | MCP 端点 | 部署方需要提供的凭据 | 备注 |
| --- | --- | --- | --- | --- |
| github | GitHub | `https://api.githubcopilot.com/mcp/` | GitHub OAuth App 的 `client_id` / `client_secret` | 必须自备 OAuth App；无 MCP OAuth 元数据，不做发现；scopes 至少 `repo read:org` |
| notion | Notion | `https://mcp.notion.com/mcp` | Public integration 的 `client_id` / `client_secret` | 官方文档明确支持复用预注册 client ID；令牌端点使用 Basic 认证 |
| gitlab | GitLab（gitlab.com） | `https://gitlab.com/api/v4/mcp` | OAuth application 的 `client_id` / `client_secret` | 预注册 OAuth app，scope `mcp`；Self-Managed 走自定义连接 |
| asana | Asana | `https://mcp.asana.com/v2/mcp` | MCP app 的 `client_id` / `client_secret` | 必须创建 MCP app；不要传 scope 参数；需在 Manage distribution 中选择 workspace |

> 核实口径：以官方文档为准；文档没写的一律不收录。DCR（动态客户端注册）是以下服务商的首选接入方式，但 MindOS 当前未实现 DCR，因此 v1 不收录：Linear、Sentry、Cloudflare、Figma、Atlassian、Stripe（官方文档未给出预注册步骤，需实测）。Slack 虽必须预注册 Slack app，但用户令牌位于 `authed_user.access_token` 且要求硬编码 app ID，需要专门的令牌适配，v1 暂不收录。冷门服务与上述服务继续由用户自定义连接。
>
> 预注册入口（供部署方获取凭据）：GitHub <https://github.com/settings/applications/new>；Notion <https://www.notion.so/my-integrations>（创建 public integration）；GitLab 群组 `Settings > Applications`（或 <https://gitlab.com/-/user_settings/applications>）；Asana <https://app.asana.com/0/my-apps>。回调地址统一填 MindOS 的 `https://<你的域名>/api/v1/mcp/oauth/callback`。

## 用户场景

| 场景 | 角色与前置条件 | 触发和预期结果 |
| --- | --- | --- |
| S-01 | 部署方 | 用运维命令填入服务商凭据并启用；不需要改代码、发版或重启，登录用户刷新设置页即可看到可连接状态 |
| S-02 | 登录用户 | 在设置 → MCP 连接看到 GitHub，点「连接」，浏览器跳到 GitHub 授权页；同意后回到设置页，提示授权成功，工具目录自动加载且连接已启用 |
| S-03 | 登录用户 | 某服务商未配置凭据或已被停用：表格行显示不可用原因与官方文档链接，不提供「连接」；自定义连接不受影响 |
| S-04 | 登录用户 | 已连接后重新授权、解除授权、停用或删除；行为与自定义连接一致，重新授权后目录与启用状态自动恢复 |
| S-05 | 登录用户 | 已有自定义 OAuth/Bearer 连接；升级后列表、编辑、刷新、授权流程均不变 |
| S-06 | 部署方 | 轮换服务商的 client secret：新连接使用新凭据；已有连接继续使用创建时保存的旧凭据，直到用户重新授权或删除后重连 |

## 可验证的验收标准

| 需求编号 | 对应场景 | 给定 / 当 / 则 | 验收方式 |
| --- | --- | --- | --- |
| R-01 | S-01、S-03 | 给定已登录用户，当请求 `GET /api/v1/mcp/providers`，则从数据库返回全部服务商（含停用）：`id`、`slug`、`name`、`description`、`docs_url`、`auth_mode`、`enabled`、`configured`；`configured` 表示启停状态与凭据齐全且端点通过公网 HTTPS 校验，随每次请求实时计算；不返回客户端 ID/密钥；MCP 未启用时与现有接口一样返回 `MCP_DISABLED` | Handler/服务测试断言字段、动态读取（改库后立即反映）与无敏感值 |
| R-02 | S-02 | 给定服务商已配置，当请求 `POST /api/v1/mcp/providers/:provider/connect`，则为该账号创建（或复用）连接、返回 `connection` 与 `authorization_url`；重复调用不产生第二条连接 | 服务测试：首次创建、重复复用、唯一索引冲突 |
| R-03 | S-03 | 给定服务商未配置或已停用，当点击连接或调用接口，则返回可读错误（不暴露密钥与内部细节），前端不发起跳转 | Handler/前端测试 |
| R-04 | S-02 | 给定 OAuth 回调成功，当前端回到 MCP 页，则对 provider 连接自动拉取工具目录并启用；目录拉取失败时保留「已授权」状态并提示重试，不把连接误报为可用 | 前端测试 + 服务测试；失败注入 |
| R-05 | S-04 | 给定 provider 连接，当编辑，则只允许改名称与启用状态；尝试通过接口改端点、鉴权方式或客户端凭据返回参数错误 | 服务测试逐字段拒绝 |
| R-06 | S-04、S-05 | 给定自定义连接，当列出、创建、编辑、刷新、授权、删除，则行为与升级前一致；`provider` 为空 | 既有 MCP 测试全量回归 |
| R-07 | S-01、S-06 | 给定运维命令更新服务商元数据或凭据，则服务端下一次读取生效，不需要重启；已存在连接仍使用创建时加密保存的旧凭据 | 服务测试：更新后读取到新值；文档注明轮换方式 |
| R-08 | S-02、S-04 | 给定服务商 OAuth 缺少 `iss` 响应（未实现 RFC 9207），当走内置连接授权，则按记录中的固定端点与豁免策略完成授权；自定义连接仍要求 `iss` | OAuth 流程测试（pinned provider 分支） |
| R-09 | S-02、S-03 | 给定 MCP 设置页，当渲染内置服务区，则每个服务商一张卡片（名称、说明、文档链接、状态、操作）；未配置服务商显示「部署方未配置」和官方文档链接且不发起连接；已连接服务商在卡片内显示授权与启用状态，并提供「重新授权」「测试并刷新」「管理」；下方自定义连接列表默认不重复显示内置服务商连接，点「管理」时按需展示该连接的工具、编辑、解除授权和删除入口；窄屏单列且操作不被遮挡；自定义连接列表结构不变 | 前端测试：卡片语义、各状态与操作、已连接状态由 `provider` 关联连接得出、内置连接默认不出现在自定义列表、管理可按需展开、无配置时不跳转 |
| R-10 | S-01、S-06 | 给定部署方运维命令，当新增、更新、启停或删除服务商，则校验端点与必填字段、client secret 加密落库、列表不回显明文；已有连接引用服务商时删除被拒绝并提示先停用；命令不需要服务端重启 | CLI/服务测试：字段校验、加密往返、外键拒绝、动态读取 |

## 非功能要求

| 需求编号 | 可验证约束 | 验收方式 |
| --- | --- | --- |
| NFR-01 | 凭据隔离：服务商 client secret 与连接凭据都用现有 AEAD 加密保存；普通用户只能看到/操作自己的连接；日志、错误和列表不含密钥 | 加密/隔离测试回归；错误路径断言 |
| NFR-02 | 端点安全：MCP 端点与授权/令牌/文档地址必须是公网 HTTPS，写入时通过现有 `NormalizeEndpoint` 等校验；服务端读取时再校验一次，不可由用户输入覆盖 | CLI/单元测试拒绝非 HTTPS 或内网地址 |
| NFR-03 | 失败安全：服务商未配置、OAuth 失败、目录拉取失败都不得留下启用但不可用的连接；授权失败不改变已有可用连接 | 失败注入测试 |
| NFR-04 | 兼容性：`mcp_connections` 旧行 `provider` 为 NULL；旧客户端忽略新增响应字段；现有 RPC 形状不变 | 迁移测试、旧测试回归 |
| NFR-05 | 动态配置：服务商列表与连接流程每次读取数据库，不依赖启动时快照；不新增后台任务或外部依赖；授权发现与目录拉取沿用现有超时与并发限制 | 服务测试：修改数据库后立即生效；现有 MCP 测试 |

## 待确认问题

- （已定案）v1 内置清单为 GitHub、Notion、GitLab、Asana（理由见上表）；Slack 不收录——token 响应把用户令牌放在 `authed_user.access_token`，需要专门代码适配，继续由自定义连接或后续版本支持。
- TODO：后续是否为服务商管理补一个仅部署方可见的网页后台（当前按非目标处理，运维命令已满足免重启要求）。
