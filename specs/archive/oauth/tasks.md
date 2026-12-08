# GitHub 第三方登录与 MCP OAuth 授权实施任务

Status: Implemented

依据 [需求](requirements.md) 和 [设计](design.md)，每项先添加针对性回归测试，再实现和验证。

- [x] T-01 共享 OAuth 协议与短期流程持久化。涉及平台包、迁移、回调日志和出站传输。验证 state 用途与绑定、重放、过期、PKCE、发现、兑换及刷新请求。
- [x] T-02 GitHub 第三方登录。涉及 `auth` 的 GitHub 用户 ID、已验证邮箱、绑定与会话登录，以及登录页和设置页。验证显式绑定、注册限制和回调重放。
- [x] T-03 MCP OAuth。涉及鉴权配置、回调、按连接刷新和撤销，以及连接设置。验证账号隔离、轮换令牌、撤销和旧批准约束。
- [x] T-04 集成验证和发布说明。前端 lint、test、build，后端 build、vet、竞态和独立 PostgreSQL，更新 README、架构和历史记录。

## 验证记录

- 后端构建、vet 和独立 PostgreSQL 上的全量竞态测试通过。覆盖 GitHub 绑定和首次注册、会话撤销、重复回调、OAuth 令牌刷新、跨账号校验、旧审批和迁移回滚。
- 前端 lint、128 项测试和生产构建通过。测试覆盖 GitHub 登录、绑定、失败反馈和 MCP OAuth 连接设置。
- 真实 GitHub OAuth App 和 OAuth MCP 客户端未提供。Chrome 调试端点未连通，真实服务与浏览器联调留待部署验收。
