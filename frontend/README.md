# MindOS 前端

React 单页应用，开发期跑在 5173，`/api` 请求代理到本地 Go 服务 8080。生产同源托管暂未实现。

## 技术栈

| 层 | 选型 | 说明 |
|---|---|---|
| 构建 | Vite 8 | 无 SSR，纯静态产物 |
| 框架 | React 19 + TypeScript | `strict` 开启，`verbatimModuleSyntax` 强制 `import type` |
| 样式 | Tailwind CSS v4 | 无 `tailwind.config.js`，主题写在 `src/index.css` 的 `@theme` |
| 组件 | shadcn/ui（复制式） | Button / Card / Badge / Skeleton / Select / Toast / Drawer / Modal 等在 `src/components/ui/`；通用 Markdown 在 `src/components/markdown.tsx` |
| 图表 | ECharts 6 | 按需注册 Bar/Line/Pie 与 CanvasRenderer；封装在 `src/components/chart.tsx`，工作台懒加载 |
| 路由 | React Router 8 | `createBrowserRouter`，路由表在 `src/app/router.tsx` |
| 数据 | TanStack Query 5 | 服务端状态一律走 Query，不复制进本地 state |
| 测试 | Vitest 5 + Testing Library | jsdom 环境，`src/test/` 放 setup 与工具 |

**环境**：使用 Node 24（本项目在 WSL 内验证的是 24.22.1）。如果 IDE 任务或非交互 shell 没加载 nvm，需要显式加 PATH：

```bash
export PATH=$HOME/.nvm/versions/node/v24.22.1/bin:$PATH
```

## 目录结构

```text
frontend/
├── src/
│   ├── api/            统一客户端、错误模型、接口类型镜像
│   │   └── test/       对应模块的测试（约定：测试只放 test/ 子目录）
│   ├── app/            App 组合根、路由表、应用外壳、命令面板、快捷键与主题
│   │   └── test/
│   ├── components/     业务无关组件（空态、错误态、状态标签、图表）
│   │   └── ui/         shadcn/ui 基础组件
│   ├── lib/            cn() 等纯工具
│   ├── pages/          六个页面 + 404
│   │   └── test/
│   └── test/           共享测试设施：setup、fixtures、renderApp、位置约定自检
└── vite.config.ts      Tailwind 插件、@ 别名、/api 代理、Vitest 配置
```

## 命令

```bash
npm ci               # 首次安装锁定依赖
npm run dev          # 开发服务器 http://localhost:5173
npm run lint         # ESLint（扁平配置）
npm run test         # Vitest 单次运行
npm run test:watch   # 监听模式
npm run build        # tsc --noEmit && vite build，产物在 dist/
```

三项门禁（lint / test / build）必须同时通过才算阶段完成。

## 开发约定

**编码规范（导出、渲染纪律、类型、命名、提交前自查）见 [CONVENTIONS.md](CONVENTIONS.md)。** 下面只写本项目特有的约定：数据怎么取、错误怎么表达、页面怎么加。

**交互与组件**

- 基础控件只用 `src/components/ui/`：Button、Input、Textarea、Select、Toast、Drawer、Modal 等，不另写一套。
- 右侧抽屉 `Drawer` 用于持续编辑（写笔记、新增和编辑记忆）；记忆表单铺满抽屉内容区，短视口在抽屉内部滚动。`Modal` 用于上传文件、筛选、确认、添加和编辑模型等短流程，不挤压页面内容。
- 知识库的「上传文件」只打开导入弹框；在弹框内点「选择文件」后才打开系统文件选择器。
- 文档、待办、会话和对话模型共用 `DeleteConfirmDialog`，确认前展示删除目标与后果。知识库分类与标签在弹框中编辑，取消不保存。
- 任务页新建和编辑待办复用写笔记的右侧抽屉，表单填满抽屉内容区，描述随高度伸展。删除在弹框中确认。操作失败时抽屉/弹框保持打开，原因用 Toast 提示，可直接重试。
- 日期和时间输入使用共享 `Input`，支持点击整框打开浏览器选择器，并保留原生键盘与图标操作。
- 对话区离底部超过 160 像素时在输入框上方居中显示「回到底部」，与输入区保留 16 像素间距。上翻阅读时不跟随流式回复，回到底部后恢复跟随。
- 列表当前项用低对比背景高亮，不额外叠滑动指示器；`aria-current` 始终是当前页/当前项的真值。
- 正文统一用 `components/markdown.tsx`；对话和知识库共用，HTML 默认转义。
- 页面外壳是「48px 图标栏 + 232px 模块侧栏 + 主内容」。对话与知识库自带列表面板，模块侧栏整栏不渲染；窄屏（`< 768px`）隐藏模块侧栏，导航仍由图标栏完成。
- 全局快捷键：`Ctrl/⌘ K` 或 `?` 打开命令面板，`g d/c/k/m/t/s` 跳转模块；输入框内只响应带修饰键的组合。命令面板支持方向键选择、Enter 执行、Esc 关闭。
- 主题深色优先，亮色通过 `.light` 类切换，偏好写在 `localStorage.mindos.theme`；切换时用 `theme-transitioning` 做短暂过渡。`prefers-reduced-motion` 下动画与过渡被压缩。
- 流式状态、按会话判断生成中、路由切换的边界见 [docs/design/frontend-state.md](../docs/design/frontend-state.md)。

**数据**

- 服务端状态只走 TanStack Query；查询键集中在 `src/api/system.ts` 的 `queryKeys`，统计键集中在 `src/api/stats.ts` 的 `statsKeys`，不散写。
- 工作台的聚合数字来自只读接口：`/stats/overview`、`/stats/qa?days=14`、`/activity?limit=20`；知识库侧栏使用 `/stats/knowledge`。`/stats/memory` 已提供聚合与类型，但当前页面尚未接入，不在界面上假装有图表。这些接口按账号隔离，缺字段的兜底集中在 `src/api/stats.ts`。
- 接口类型在 `src/api/types.ts` 手工镜像后端 JSON，字段保持 snake_case，不引入 camelCase 转换层。
- 后端接口没实现就显示"尚未接入"，**不摆模拟数据、假图表**。
- 失败态必须写出原因并提供重试入口；空态与失败态分开表达。

**错误**

- 所有请求经 `apiRequest`，它在唯一一处解信封 `{ code, message, data, request_id }`。
- 失败抛 `ApiError`，`kind` 区分 `network` / `timeout` / `aborted` / `http` / `business` / `malformed`，不要靠 `message` 字符串判断。
- 展示用 `describeError(error)`，不将 `request_id` 等诊断字段拼入用户文案。聊天失败卡片也不展示请求编号、运行编号或诊断详情。
- **用户操作的结果统一走 Toast**：登录/注册/退出、保存、删除、导入、测试、授权、审批提交等成功或失败都在视口底部居中提示；成功、失败与普通信息各有图标、颜色和状态文字。普通提示约 4 秒、失败约 7 秒后自动消失，也可手动关闭；`ToastProvider` 挂在应用根部，跨路由跳转不丢提示。不要在按钮上下左右再放结果文本框。
- 只有两类反馈保留就地展示：数据加载失败（`ErrorState`/页内重试）和字段级输入校验（如标签格式、密码长度提示）。它们需要持续可见或紧贴输入项，不属于一次性操作结果。
- 普通 API 的常见失败由后端提供中文提示，页面不根据状态或有无英文自行改写 `message`。遇到 `INTERNAL`，只展示通用提示，不展示内部异常。

**页面与路由**

- 导航项的路径、名称、图标与 `g` 序列快捷键集中在 `src/app/modules.ts`；图标栏和模块侧栏标题都从这里取，不各写一份。
- 页面标题只放名称和操作；用列表、分隔线与原生表单表达层级。空态只说当前状态，诊断信息按需展开，失败原因留在操作附近。
- 新增页面：`modules.ts` 加一条 → `src/pages/` 建组件 → `router.tsx` 挂到 `AppShell` 的 children → 在 `app.test.tsx` 里补一条可见性用例；如需全局快捷键，在 `AppShell` 的 `useKeyboardShortcuts` 映射里补一行。
- 导航由 48px 图标栏承担：图标按钮带 `aria-label` 与 `title`（含快捷键提示），当前项用 `aria-current="page"`。模块侧栏只补充模块内导航（快捷操作、待办筛选、记忆标签、设置分类），不是第二套主导航。
- 设置区是四个子页：`/settings/models`、`/settings/mcp`、`/settings/status`、`/settings/runtime`，`/settings` 重定向到对话模型；带 `mcp_oauth` 的旧 OAuth 回调地址会保留查询串落到 MCP 子页。分类定义在 `src/app/settings-sections.ts`，宽屏模块侧栏与窄屏顶部标签共用；每个子页独立加载自己的接口。
- 设置页的卡片表面复用 `.glass-surface` 的边框与圆角；其余面板直接用 `--surface` / `--border` 令牌。旧版的玻璃模糊、光标光斑和倾斜效果已全部移除，不再新增此类装饰。
- 知识页是第一个真实业务页：上传走 `FormData`（客户端只在 `apiRequest` 一处判断，不手写 `Content-Type`），分块偏移是**码点**而不是 UTF-16 下标；需要高亮原文时用 `Array.from(text).slice(start, end)`，不要用 `String.slice`。
- 问答页（`/chat`）的 SSE **不用 EventSource**：它只支持 GET、带不了 JSON body，而多轮提问 `POST /conversations/:id/messages` 以及单轮 `POST /ask` 都用 JSON body。所以 `src/api/ask.ts` 共用 fetch + ReadableStream 解析：按空行切事件、去掉 `\r`、跳过坏事件、流结束时分发缓冲里最后一条。
- 对话助手 Lore 用正文检索回答知识库问题，按配置可查询文档元数据和待办。正文里的 `[n]` 只有收到匹配的 citation 映射才渲染成链接（`/knowledge?doc=&chunk=` 深链）；没有映射的编号保持纯文本，不触发整段撤回。Lore 提交的待办变更在同一轮的审批卡处理。用左右箭头切换，全部选定批准或拒绝后才一次提交；输入「批准」不执行操作。
- 记忆页按个人画像、全部记忆和待确认组织开放条目，支持搜索、手动新增编辑、设置范围/有效期/置顶、归档恢复、版本与来源。默认自动记忆，可改为仅建议或关闭；待确认项不参与回答。聊天宽屏右侧（视口至少 1500px）显示会话记忆，窄屏通过浮动按钮打开抽屉，可对当前会话关闭长期记忆。候选独立轮询，不延长回答流。
- 个人画像只展示少量稳定的事实和行为记忆。项目进度、近期状态、归档条目的查看与编辑在「全部记忆」。
- 对话切页或切会话不停止生成；回复在后台结束时，从会话缓存恢复最新一轮，不必刷新。回读历史按消息 ID 合并，同样的问题可以在不同轮次重复出现。

## 测试

```bash
npm run test                                  # 全部
npx vitest run src/pages/test/settings.test.tsx   # 单个文件
```

- **测试只放对应目录的 `test/` 子目录**，不与业务文件混放（规则见 `CONVENTIONS.md` 第 9 节，由 `src/test/placement.test.ts` 强制执行）。
- `src/test/render-app.tsx` 用真实路由表 + 独立 QueryClient 渲染整页，路径由参数指定；它同时包了 `ThemeProvider`，主题切换用例与线上结构一致。
- `src/test/fixtures.ts` 提供信封、状态、配置与统计数据的固定数据，避免每个用例手写一大坨 JSON。
- 请求用 `vi.stubGlobal('fetch', ...)` 替换，不启真实后端；`afterEach` 里 `vi.unstubAllGlobals()`。
- 覆盖重点：成功解析、六类失败分支、加载态、空态、重试后恢复。
- jsdom 没有 canvas，工作台和整壳用例用 `vi.mock('@/components/chart', () => ({ Chart: () => null }))` 替掉 ECharts；图表本身只在浏览器验收里看。
- 视觉验收用现有浏览器打开开发服务器（`localhost:5173`），登录后检查桌面和手机宽度、图标栏与模块侧栏的收起、命令面板的过滤/方向键/Enter、`g` 快捷键与 `?`，以及深色/亮色切换；再用开发者工具模拟 `prefers-reduced-motion: reduce` 检查一次。

## 当前限制

- 设置区「运行配置」子页只读（改 `backend/.env` 并重启）；**对话模型子页除外**——它读写数据库里的 `chat_models`，改完立即生效。
- 问答是多轮会话：历史落数据库，待审批操作跨刷新保留；审批前正文落 `agent_approval_batches.partial_answer`，SPA 内切回会话或对话页时 live store 直接显示已有正文。审批后的续跑也按会话接入 live。**整页刷新、关闭浏览器或直接改地址栏仍会断开 SSE**，后端 run 会取消。
- 知识页支持导入、筛选、删除与重建向量；分块一次最多显示 100 条。Markdown/笔记按正文渲染，纯文本保留原始换行。
- 主题深色优先：无保存值时默认深色，亮色通过 `.light` 切换，偏好存在 `localStorage.mindos.theme`；`index.html` 的内联脚本与 `ThemeProvider` 使用同一套判定，刷新不闪错主题。
- 图表按需加载并单独分包（ECharts + zrender），工作台首屏不下载图表代码；`npm run build` 输出各包体积，新增图表类型时留意是否又把图表拉回主包。
- 生产构建产物尚未由后端托管。
