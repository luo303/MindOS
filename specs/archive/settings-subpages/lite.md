# 设置页拆分为四个子页面：精简规格

Status: Implemented

适用于单模块、低风险、不改变共享接口、持久化或权限边界的小功能。

## 背景与范围

- 场景与目标：当前 `/settings` 把「对话模型」「MCP 连接」「系统状态」「运行配置」四个区块堆在一个长页面里（`frontend/src/pages/settings.tsx`），左侧设置导航只是锚点滚动并跟随滚动高亮（`AppShell.tsx` 的 `SettingsNav`，依赖 `data-settings-scroll` 和 MutationObserver）。四块内容都会持续增长，长页面难以直达，也难判断当前在哪。改为四个子页面，左侧导航只负责路由切换。
- 范围：
  - 路由：`/settings/models`、`/settings/mcp`、`/settings/status`、`/settings/runtime`；`/settings` 重定向（`<Navigate replace>`）到 `/settings/models`。四个 URL 可直接深链。
  - 左侧设置导航改为 `NavLink`，按当前路由高亮；删除锚点滚动跟随逻辑。
  - 窄屏（`< 768px`）模块侧栏整体隐藏（现状），设置内容区顶部增加横向子页标签，保证窄屏仍能切换四个子页面。
  - 每个子页面保留原区块的标题、说明、操作按钮与数据加载：对话模型（添加模型）、MCP 连接（添加连接）、系统状态（刷新状态）、运行配置。
- 非目标：
  - 不改四个区块内部功能与既有接口（`/chat-models`、`/mcp/connections`、`/system/status`、`/settings`）。
  - 不改 `SettingsLayout` 的限宽、卡片与表格视觉。
  - 不做设置项搜索、锚点链接或子页面懒加载（包体积不变）。

## 验收标准

- R-01：给定已登录用户，当访问 `/settings`，则重定向到 `/settings/models` 并显示「对话模型」页，左侧「对话模型」高亮。
- R-02：给定设置区任意子页面，当点击左侧导航的另一个分类，则切换到对应子页面（URL 变化、内容替换）、高亮同步，浏览器前进/后退可还原。
- R-03：给定直接打开 `/settings/status` 或 `/settings/runtime`，则对应页面独立加载自己的数据；其中一个接口失败只影响本页，不影响其他子页。
- R-04：给定窄屏（< 768px），则内容区顶部显示四个子页标签，点击可切换；给定宽屏，则不显示这排标签（左侧导航已承担）。
- R-05：给定原页面的操作——添加模型、添加连接、刷新系统状态——在各子页仍可用；模型/MCP 对话框的打开、保存、删除、授权流程不变。
- R-06：`npm run lint`、`npx tsc --noEmit`、`npx vitest run`、`npm run build` 全过；现有设置相关测试更新后通过。

## 方案与影响

- 路由（`frontend/src/app/router.tsx`）：`settings` 改为带子路由的结构。父级渲染新的设置外壳（标题栏 + 窄屏标签 + `<Outlet />`），index 路由重定向到 `models`；`models`/`mcp`/`status`/`runtime` 各自渲染独立页面组件。
- 旧回调兼容：后端 MCP OAuth 回调目前仍重定向到 `/settings?mcp_oauth=...`。index 重定向在发现 `mcp_oauth` 查询参数时改投 `/settings/mcp` 并保留查询串，用户仍能看到授权结果提示；等内置 MCP 服务商规格把回调地址改为 `/settings/mcp` 后这段兼容仍成立。
- 页面拆分（`frontend/src/pages/settings/`）：
  - `models-page.tsx`：`ChatModelsCard` + 「添加模型」。
  - `mcp-page.tsx`：`MCPConnectionsCard` + 「添加连接」。
  - `status-page.tsx`：原 `SystemStatusPanel` 与 `/system/status` 查询迁移过来，保留「刷新状态」。
  - `runtime-page.tsx`：原 `RuntimeSettingsPanel`、`EmbeddingRow` 与 `/settings` 查询迁移过来。
  - `settings.tsx` 退化为外壳（或删除后由 `settings-shell.tsx` 承接），不再同时发起两个查询：模型页和 MCP 页不依赖系统状态/运行配置请求。
- 侧栏（`AppShell.tsx`）：`pathname.startsWith('/settings')` 才渲染 `SettingsNav`；`activeModule` 对 `/settings/*` 做前缀匹配，避免子页被当成未知模块。`navSections` 改为 `{ label, icon, to }`，删除滚动监听、MutationObserver 与 `data-settings-scroll` 依赖。`SettingsLayout` 继续作为滚动容器。
- 窄屏标签：外壳内容区顶部渲染一组 `NavLink`（`md:hidden`），与侧栏共用同一份定义，`aria-current` 标记当前项。
- 命令面板与快捷键 `g s` 仍指向 `/settings`，由重定向落到默认子页；命令面板里的设置入口无需改动。
- 测试（`frontend/src/pages/test/settings.test.tsx`）：改为按路由渲染（`renderApp('/settings/models')` 等），覆盖默认重定向、导航切换、深链、窄屏标签（用 `matchMedia`/容器宽度不便模拟时至少断言标签存在且链接正确）、各页独立加载与失败隔离。
- 异常：子页数据请求失败沿用各自的 `ErrorState` 与重试；切页是纯客户端路由，不额外请求。回退策略：本改动不涉及持久化，回退只需还原路由与组件。

## 任务

先审核再实现；一次一个任务，相关测试通过才勾选。

- [x] T-01：子页面拆分、嵌套路由与外壳导航
  - 对应需求：R-01、R-02、R-04、R-05
  - 说明：页面拆分与路由互相依赖（子路由必须挂到真实页面组件才能通过测试），合为一个任务交付。
  - 改动文件：`frontend/src/pages/settings.tsx` 拆分为 `settings-shell.tsx`、`models-page.tsx`、`mcp-page.tsx`、`status-page.tsx`、`runtime-page.tsx`；`frontend/src/app/settings-sections.ts`（分类唯一来源）；`frontend/src/app/router.tsx`（嵌套路由、index 重定向与旧回调兼容）；`frontend/src/app/AppShell.tsx`（前缀匹配、NavLink、删除滚动跟随、窄屏标签）；`frontend/src/pages/settings/settings-layout.tsx`（外壳容器与加载占位）；更新 `settings.test.tsx` 的入口路径与导航相关用例。
  - 验收方式：`npx vitest run src/pages/test/settings.test.tsx`；确认 `/settings` 重定向、导航高亮、前进后退与旧回调地址。
- [x] T-02：独立加载与失败隔离的测试补强
  - 对应需求：R-03、R-06
  - 改动文件：`settings.test.tsx` 补充各子页只请求自己的接口、单页失败不影响其他页的用例；按页拆分原「一次性渲染三块」的断言。
  - 验收方式：`npx vitest run src/pages/test/settings.test.tsx src/pages/test/*`；`npm run lint && npx tsc --noEmit && npm run build`。
- [x] T-03：文档与门禁
  - 对应需求：R-06
  - 改动文件：`docs/history.md` 记录设置子页改造；如需同步 `frontend/README.md` 的路由说明。
  - 验收方式：前端四项门禁全过；全量 `npx vitest run`。
