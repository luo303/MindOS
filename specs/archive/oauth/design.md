# GitHub 第三方登录与 MCP OAuth 授权设计

Status: Implemented

需求见 [requirements.md](requirements.md)。

## 接口

| 路径 | 访问约束 | 契约 |
| --- | --- | --- |
| GET /auth/github | 公开 | GitHub 登录是否可用 |
| POST /auth/github/start | 同源 | 返回授权地址，设置短期浏览器绑定 Cookie |
| POST /auth/github/link | 登录且同源 | 绑定当前会话，返回授权地址 |
| GET /auth/github/callback | 浏览器回跳 | 校验一次性授权。登录成功进入工作台，绑定返回设置 |
| GET /auth/github/link | 登录 | 查询当前账号是否已绑定 |
| POST /mcp/connections/:id/oauth/start | 登录且同源 | 读取当前连接及配置版本，发现授权域和范围，返回授权地址 |
| GET /mcp/oauth/callback | 登录回跳 | 校验同一会话、版本及资源，兑换并加密写入授权，跳回设置 |
| DELETE /mcp/connections/:id/oauth | 登录且同源 | 删除本地授权、停用连接、撤销旧工具目录 |

接口位于 `/api/v1`。固定前端公开来源 `OAUTH_PUBLIC_ORIGIN` 推导两个回调地址，生产使用 HTTPS。回调响应禁缓存、设置 Referrer-Policy，日志不保存查询串。失败跳转仅传应用定义的结果码。

## 模块和数据

- `platform/oauth` 放元数据发现、PKCE S256、授权码交换与刷新、短期流程状态。PostgreSQL 存随机 state 的哈希、用途、绑定哈希、密文和到期时间；原子认领并删除，绑定不符不消费。
- `auth` 固定 GitHub 授权端点和用户 API，只配置 OAuth App 客户端 ID 和密钥。回调使用访问令牌请求 GitHub `/user`，按数字 ID 查本地身份。已有账号只经已登录的绑定入口关联。开放注册时，未绑定的身份以 GitHub 验证过的邮箱创建账号，邮箱冲突时要求用户显式绑定。登录沿用会话 Cookie。
- `mcp` 在连接行新增 OAuth 模式、所属客户端 ID、加密的客户端秘密和授权。授权绑定配置版本、issuer 和目标 `resource`。已有 Bearer 行沿用既有密文。刷新使用有截止时间的库级认领和条件写回，HTTP 在事务外。普通刷新维持配置版本。重绑、改端点、换鉴权和解除授权使旧版本不可继续调用，重新发现并授权目录。
- MCP OAuth 授权和交换使用相同 resource 参数，动态发现地址经受限公网 HTTP 客户端验证。共享回调验证 RFC 9207 的 issuer，避免授权码误交给其他授权服务。提交新授权时再次核对当前 MindOS 会话。OAuth 令牌在进入现有 MCP 传输前解析，业务请求继续遵守原单次发送许可。
- 前端复用登录页、设置连接表单和操作按钮。正常态只显示必要操作，回调结果在登录页或设置页就地显示。

## 异常与发布

流程过期或已消费时重新发起。服务商拒绝或发现、兑换失败保持本地配置。刷新令牌失效要求用户重新授权，临时网络错误保留授权并等待短期刷新租约结束。初始化或发现目录遇到 401 时可更新令牌并重做预检；工具调用仍只有原发送机会。交换和刷新期间改配置或撤销时丢弃晚到结果。部署者先执行配对 SQL 迁移，再配置公开来源和 GitHub App。回退前备份 GitHub 绑定，解除 OAuth 连接并处理活动审批。

真实联调依赖 GitHub OAuth App 和目标 MCP 的预注册客户端。自动化使用独立数据库和本地协议服务。
