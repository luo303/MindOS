# GitHub 独立账号任务

Status: Implemented

依据 [需求](requirements.md)和[设计](design.md)。经项目所有者审核后按顺序实施，每项验收通过后勾选。

- [x] T-01 落地独立账号和历史绑定迁移。
  - 对应 R-02、R-03、NFR-02、NFR-03。
  - 在迁移中修改邮箱唯一索引，移除历史 GitHub 绑定并撤销受影响账号的旧会话，更新数据库注释与后端最低迁移版本。用独立 PostgreSQL 检查 ID 与数据归属、会话撤销、注释覆盖、回滚及回滚拒绝路径。
  - 在 `auth` 中调整邮箱查询和 GitHub 专属账号检查，覆盖同邮箱账号两种创建顺序，并验证并发建号与工作区隔离。
  - 独立 PostgreSQL 16 上通过迁移、回滚、数据库注释覆盖、账号归属和并发建号测试。

- [x] T-02 完成登录流程和界面切换。
  - 对应 R-01 至 R-05、NFR-01、NFR-04。
  - 移除绑定路由和设置卡片，保留现有 GitHub 登录路径和回调。验证打开和关闭注册、已有 GitHub 用户、拒绝或重放授权，以及同邮箱双账号正常登录。
  - 更新 README 和架构文档。运行前端 lint、test、build 和后端 build、vet、含独立 PostgreSQL 的竞态测试，覆盖 MCP 授权回归。
  - 后端构建、vet 和独立 PostgreSQL 全量竞态测试通过。前端 lint、125 项测试和生产构建通过。GitHub 回调由受控测试服务验证，真实 GitHub OAuth 未联调。
