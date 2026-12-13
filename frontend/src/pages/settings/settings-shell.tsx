import { NavLink, Navigate, Outlet, useLocation } from 'react-router'

import { settingsSections } from '@/app/settings-sections'
import { cn } from '@/lib/utils'

/**
 * 设置区外壳：标题栏、窄屏分类标签与子页面出口。
 *
 * 宽屏的分类导航在模块侧栏里（见 AppShell 的 SettingsNav）；窄屏侧栏隐藏，
 * 所以这里补一排可横向滚动的标签。两处共用 settingsSections，避免顺序分叉。
 * 滚动容器由各子页的 SettingsLayout 提供。
 */
export function SettingsShell() {
  const { pathname } = useLocation()
  const current = settingsSections.find((section) => section.path === pathname) ?? settingsSections[0]

  return (
    <div className="flex h-full min-h-0 flex-col">
      <header className="flex h-12 shrink-0 items-center gap-3 border-b border-border px-4">
        <h1 className="text-sm font-semibold text-primary">设置</h1>
        <span className="text-tertiary">/</span>
        <p className="min-w-0 truncate text-xs text-tertiary">{current.label}</p>
      </header>

      <nav
        aria-label="设置分类"
        className="flex shrink-0 gap-1 overflow-x-auto border-b border-border px-3 py-2 md:hidden"
      >
        {settingsSections.map((section) => (
          <NavLink
            key={section.key}
            to={section.path}
            className={({ isActive }) =>
              cn(
                'flex shrink-0 items-center gap-1.5 rounded-md px-3 py-1.5 text-xs transition-colors',
                isActive
                  ? 'bg-surface-active text-primary'
                  : 'text-secondary hover:bg-surface-hover hover:text-primary',
              )
            }
          >
            <section.icon size={14} strokeWidth={1.75} aria-hidden="true" />
            <span>{section.label}</span>
          </NavLink>
        ))}
      </nav>

      <Outlet />
    </div>
  )
}

/**
 * 旧入口 `/settings` 默认落到「对话模型」。
 *
 * 后端自定义 OAuth 回调仍重定向到 `/settings?mcp_oauth=...`，内置服务商回调重定向到 `/settings/mcp?mcp_oauth=...`：带这个参数时
 * 改投 MCP 子页并原样保留查询串，授权结果提示才不会丢。
 */
export function SettingsIndexRedirect() {
  const { search } = useLocation()
  const params = new URLSearchParams(search)
  const pathname = params.has('mcp_oauth') ? '/settings/mcp' : '/settings/models'
  return <Navigate to={{ pathname, search }} replace />
}
