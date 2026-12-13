# Linear 风格前端完全重构：任务

Status: Implemented

依据：[需求](requirements.md) · [设计](design.md)。按依赖顺序拆成可单独验证的任务。先获审核，再一次实现一个任务；相关测试通过后勾选。

- [x] T-01：阶段一——设计系统与基础控件
  - 对应需求：`R-01`、`R-10`、`R-11`、`NFR-04`、`NFR-05`
  - 结果：`src/index.css` 重写为深色优先的语义令牌；`theme.tsx` + `theme-context.ts` 管主题；`components/ui/*` 与空态、错误态、状态标签按 Linear 密度重做。`index.html` 的首屏主题脚本与 `ThemeProvider` 使用同一套 `.light` 判定。
  - 验证：`npm run lint`、`npx vitest run`（20 文件 / 125 用例）、`npm run build` 全过；浏览器检查深/亮主题、刷新保持与 `prefers-reduced-motion`。
- [x] T-02：阶段一——应用外壳、双层侧栏与命令面板
  - 对应需求：`R-01`、`R-02`、`R-11`
  - 结果：`AppShell.tsx`、`command-palette.tsx`、`use-keyboard-shortcuts.ts`；导航定义收敛到 `src/app/modules.ts`（图标、路径、名称、`g` 快捷键）。原 `workspace-nav.tsx` 不再需要，未保留。
  - 验证：测试覆盖导航项、顺序与 `aria-current`；浏览器验证 ⌘K/Ctrl+K、过滤、↑↓/Enter、Esc、`g d` 等序列键与窄屏布局。注：窄屏不提供模块侧栏抽屉，保留图标栏，模块内导航由页内标签/筛选承担（见需求 S-01）。
- [x] T-03：阶段一——登录、注册与 404
  - 对应需求：`R-03`、`R-10`、`R-11`
  - 结果：`auth-shell.tsx`、`login.tsx`、`register.tsx`、`not-found.tsx` 重做。auth 测试通过；浏览器检查未登录跳转、GitHub 条件按钮、两主题可读。
- [x] T-04：阶段二——工作台视图
  - 对应需求：`R-04`、`R-12`、`R-11`
  - 结果：`dashboard.tsx` 改为 KPI + 近 14 天回答质量堆叠柱状图 + 关键指标 + 活动流；新增 `src/api/stats.ts`、`src/components/chart.tsx`、`chart-config.ts`，ECharts 懒加载并独立分包。后端新增只读 `stats` 模块与 `/stats/overview`、`/stats/qa`、`/stats/knowledge`、`/stats/memory`、`/activity`。
  - 验证：工作台用例覆盖成功、失败重试与空数据；真库浏览器确认 KPI/图表/活动流；`stats` 集成测试覆盖空账号零值、账号隔离、14 天连续序列（未配置 `MINDOS_TEST_DSN` 时跳过）。
- [x] T-05：阶段二——知识库视图
  - 对应需求：`R-06`、`R-11`、`NFR-02`、`NFR-03`
  - 结果：`knowledge.tsx`、`pages/knowledge/*` 重做；侧栏消费 `/stats/knowledge` 显示 collection/tag/向量覆盖率。导入、深链、轮询与错误处理沿用原 API 行为。
  - 验证：知识导入/深链/轮询测试通过；浏览器验证深链高亮、失败重试与统计侧栏。
- [x] T-06：阶段二——任务视图
  - 对应需求：`R-08`、`R-11`
  - 结果：`tasks.tsx`、`pages/tasks/todo-list.tsx` 重做；桌面模块侧栏与移动端页内状态标签避免重复筛选，新建/编辑抽屉与删除确认保留。
  - 验证：任务 CRUD、状态切换、批量删除测试通过；浏览器检查窄屏标签与桌面筛选。
- [x] T-07：阶段三——对话视图与流式接入
  - 对应需求：`R-05`、`R-11`、`NFR-02`
  - 结果：`chat.tsx`、`pages/chat/*` 仅改视图；`src/api/*`、`pages/chat/live.ts` 与 SSE 解析未改（diff 为空）。消息区显示裁决与引用摘要。
  - 验证：chat 测试通过；浏览器验证切会话保留、审批恢复与停止。普通流断开不重连的既有边界未变。
- [x] T-08：阶段四——记忆视图
  - 对应需求：`R-07`、`R-11`
  - 结果：`memory.tsx` 重做，保留个人画像/全部记忆/待确认、新增编辑抽屉、候选决策与版本来源。
  - 验证：记忆增删改/候选决策/画像测试通过；浏览器检查标签切换与抽屉。
- [x] T-09：阶段四——设置视图
  - 对应需求：`R-09`、`R-11`、`NFR-03`
  - 结果：`settings.tsx` 按系统状态、运行配置、对话模型、MCP 连接分区；移除重复标题；密码字段不回显。
  - 验证：模型与 MCP 管理测试通过；浏览器检查分区锚点与两主题。
- [x] T-11：操作反馈统一为 Toast（2026-12-12 追加）
  - 对应需求：`R-13`
  - 结果：`ToastProvider` 提到 `App` 根部，登录页与业务页共用；登录/注册/退出、保存、删除、导入、测试、授权、审批提交失败、模型/MCP 操作全部改为成功/失败 Toast；删除确认框和表单不再内联操作错误。仅保留数据加载失败与字段级校验就地展示。
  - 验证：`npm run lint`、`npx vitest run`（20 文件 / 125 用例）、`npm run build` 全过；失败路径用例改为断言根节点 Toast。
- [x] T-10：收尾——文档与全量验收（2026-12-13 归档）
  - 对应需求：`R-11`、`R-12`、`NFR-01`～`NFR-05`
  - 已完成：`frontend/README.md`、`frontend/CONVENTIONS.md`、`docs/architecture.md`、`docs/history.md` 已更新；前端门禁全过（lint、tsc、vitest 20 文件 / 127 用例、build）；后端 `gofmt`/`go build`/`go vet`/`go test -race` 全过（集成测试无 `MINDOS_TEST_DSN` 时跳过）；API/SSE/`live.ts` diff 为空；桌面与 390px 窄屏浏览器走查完成。验收后修复工作台滚动链缺陷并补回归断言。
  - 收口：S-01 的窄屏抽屉改为图标栏 + 页内导航（已在需求中修订）；设计稿中的高级可视化延后（见 [design.md](design.md) 实现差异）；规格已于 2026-12-13 按约定归档并标记 `Status: Implemented`。

未验证项不勾选，记录阻塞原因和待补验证；所有需求应能追溯到至少一个任务。
