# GitHub 独立账号设计

Status: Implemented

依据 [需求](requirements.md)。

## 方案

保留当前 GitHub OAuth App 流程。回调使用访问令牌请求 GitHub 的 `/user`，再通过 `github_identities.github_user_id` 查找专属账号。邮箱和显示名用作账号资料，业务继续通过 `users.id` 和 `owner_id` 识别工作区。复用现有专属账号标记和 GitHub 身份表，沿用 `platform/oauth` 的协议与状态存储。 [GitHub 回调](../../../backend/internal/auth/github_handler.go) · [GitHub 身份实现](../../../backend/internal/auth/github_identity.go)

## 接口

以下路径均位于 `/api/v1`。

| 需求 | 接口 | 契约 |
| --- | --- | --- |
| R-01、R-04 | `GET /auth/github`、`POST /auth/github/start` | 登录页查询 GitHub 启用状态。发起请求经同源校验后返回授权 URL，并设置短期浏览器 Cookie。 |
| R-01、R-04 | `GET /auth/github/callback` | 继续使用现有 GitHub OAuth App 登记的回调地址。成功时签发 MindOS 登录 Cookie。关闭注册时向新 GitHub 用户显示对应提示。 |
| R-02 | `POST /auth/login`、`POST /auth/register` | 邮箱和密码只定位密码账号。相同邮箱的 GitHub 专属账号可以共存。 |
| R-05 | `GET /auth/github/link`、`POST /auth/github/link` | 从路由和前端移除，设置页撤下 GitHub 绑定卡片。 |

## 数据模型和迁移

- 保留 `users.password_hash` 中已有的 `!github-only` 标记。将 `users_email_uniq` 改为仅覆盖密码账号的部分唯一索引，密码登录采用同一个筛选条件。邮箱规范化继续在注册入口执行。更新 `users.email`、`github_identities` 和 `oauth_flows` 的中文注释。
- 在迁移事务中删除指向密码账号的 `github_identities` 行，并清理 `github_link` 类型的待回调状态。保留密码账号的 ID 和所有业务数据，也保留原 GitHub 专属账号及其身份记录。会话表没有记录登录方式，因此撤销受影响密码账号的全部旧会话。原绑定身份再次从 GitHub 入口登录时执行正常的新用户判断。
- 应用启动前验证数据库已迁移。升级前停止旧实例，避免旧绑定接口在迁移期间写入数据。
- 回滚先检查邮箱全局唯一性。独立注册产生的同邮箱账号会使旧版本索引无法建立，此时回滚在改动数据前报错并保留工作区。SQL 回滚恢复旧索引和注释，已移除的绑定仅能从升级前备份恢复。部署文档说明迁移器失败后的版本检查流程。

## 核心流程

1. 继续使用现有一次性 state、发起浏览器 Cookie 与 PKCE 处理 GitHub 登录。清理历史绑定分支，沿用短期状态有效期。
2. 在 GitHub 回调中确认数字用户 ID。查到的身份必须指向 GitHub 专属账号，账号状态校验通过后签发现有 MindOS 会话。
3. 尚无身份时，按注册配置及现有已验证主邮箱规则建号。同一事务写入用户、GitHub 身份和会话。并发回调若遇到 GitHub 身份主键冲突，本次事务回滚，再按数字 ID 读取赢家账号。
4. 登录页使用现有 GitHub 按钮和授权跳转。移除旧同邮箱冲突及引导绑定文案。

## 异常路径

| 场景 | 预期处理 | 验证方式 |
| --- | --- | --- |
| 回调过期、重复调用或浏览器不匹配 | 登录失败，用户可重新发起。 | 验证状态消费及会话数量。 |
| GitHub 请求或本地事务失败 | 记录失败阶段和请求 ID。重试前无部分写入的账号或身份。 | 受控服务或独立数据库模拟失败。 |
| 升级时存在旧绑定 | 删除历史绑定及其旧会话，保留原工作区。 | 导入 0039 数据样本后比对用户、会话及业务表。 |
| 回滚遇到同邮箱独立账号 | 保留账号及身份，返回旧邮箱约束冲突的原因。 | 验证可回滚和被拒绝的样本。 |

## 对现有模块的影响

`auth` 维护身份和会话，前端登录及设置页跟随路由调整。README 更新登录步骤、首次登录的注册条件及升级后的工作区入口。验证使用独立 PostgreSQL、受控 GitHub 测试服务和现有自动化门禁。
