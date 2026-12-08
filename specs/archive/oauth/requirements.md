# GitHub 第三方登录与 MCP OAuth 授权

Status: Implemented

## 背景与范围

用户批准共享 OAuth 协议层、GitHub 第三方登录与 MCP 授权两个业务入口。现有密码登录使用 MindOS 会话，现有 MCP 公网 HTTPS 接入使用可选 Bearer 令牌。此版本提供内置 GitHub 登录，以及支持预注册客户端的 MCP OAuth。已有账号可主动绑定自己的 GitHub 账号。开放注册时，可以使用已验证的 GitHub 邮箱创建新账号。

| 编号 | 行为 | 验收 |
| --- | --- | --- |
| R-01 | 登录页提供「使用 GitHub 登录」，设置里可以为已有账号绑定 GitHub。 | 使用测试 GitHub API 验证数字用户 ID、邮箱验证、新账号注册限制和回调重放。邮箱撞上已有账号时要求先登录原账号后显式绑定。 |
| R-02 | MCP 连接可选 OAuth，填端点和已注册客户端，走浏览器授权并返回设置。可解除和重新授权。 | 本地协议服务验证发现、PKCE、resource、授权码交换及连接隔离。原有无认证、Bearer 路径继续可用。 |
| R-03 | MCP 测试和调用共用有效 access token。到期自动刷新，授权失效可以重新授权。 | 并发刷新只兑换一次，保存轮换后的 refresh token。撤销或重绑使旧审批无效，保持逐工具授权和回执。 |
| R-04 | GitHub 登录和 MCP 授权只复用协议流程，分别校验回调用途和登录状态。 | 不同浏览器、账号、用途或版本不能消费同一授权。日志不记录回调查询串。 |

## 边界

- OAuth 本地凭据加密并按用途归属。网络请求在数据库事务外执行。服务器发现、兑换和刷新沿用受限公网出站。前端仅获取跳转地址和状态。
- 首版使用部署者注册的 GitHub OAuth App及每连接预注册 MCP 客户端。DCR 和 Client ID Metadata Document 作为后续兼容方式。MCP 沿用公网 HTTPS Streamable HTTP 和现有工具审批。
