import { useState } from 'react'
import { Link, NavLink, Outlet, useLocation, useNavigate, useSearchParams } from 'react-router'
import {
  MessageSquare,
  BookOpen,
  CheckSquare,
  Search,
  Plus,
  Moon,
  Sun,
  LogOut,
  Command,
} from 'lucide-react'

import { useLogout, useMe } from '@/app/auth'
import { modules } from '@/app/modules'
import { settingsSections } from '@/app/settings-sections'
import { useTheme } from '@/app/theme-context'
import { CommandPalette } from '@/app/command-palette'
import { useKeyboardShortcuts } from '@/app/use-keyboard-shortcuts'

/** 模块是否有子路由：设置区的子页也要让图标栏保持高亮。 */
function isModuleActive(pathname: string, modulePath: string): boolean {
  return pathname === modulePath || (modulePath !== '/' && pathname.startsWith(`${modulePath}/`))
}

export function AppShell() {
  const [commandPaletteOpen, setCommandPaletteOpen] = useState(false)
  const { theme, toggle: toggleTheme } = useTheme()
  const { pathname } = useLocation()
  const navigate = useNavigate()
  const { data: user } = useMe()
  const logout = useLogout()

  // 全局快捷键
  useKeyboardShortcuts({
    'cmd+k': () => setCommandPaletteOpen(true),
    'ctrl+k': () => setCommandPaletteOpen(true),
    'g d': () => navigate('/'),
    'g c': () => navigate('/chat'),
    'g k': () => navigate('/knowledge'),
    'g m': () => navigate('/memory'),
    'g t': () => navigate('/tasks'),
    'g s': () => navigate('/settings'),
    '?': () => setCommandPaletteOpen(true),
  })

  const activeModule = modules.find((m) => isModuleActive(pathname, m.path)) ?? modules[0]
  // 对话与知识库自带二级面板（会话列表/文档列表），不再叠加模块侧栏。
  const hasOwnSidebar = pathname === '/chat' || pathname === '/knowledge'

  return (
    <div className="app-shell">
      {/* 工作区栏 */}
      <div className="workspace-rail">
        <Link to="/" className="rail-item mb-4" title="MindOS">
          <div className="flex size-6 items-center justify-center rounded-md bg-accent text-sm font-bold text-white">
            M
          </div>
        </Link>

        <nav aria-label="主导航" className="flex w-full flex-col items-center gap-1">
          {modules.map((module) => {
            const Icon = module.icon
            const isActive = isModuleActive(pathname, module.path)
            return (
              <Link
                key={module.key}
                to={module.path}
                className={`rail-item ${isActive ? 'active' : ''}`}
                title={`${module.label} (${module.shortcut})`}
                aria-label={module.label}
                aria-current={isActive ? 'page' : undefined}
              >
                <Icon size={18} />
              </Link>
            )
          })}
        </nav>

        <div className="flex-1" />

        <button
          className="rail-item"
          onClick={() => setCommandPaletteOpen(true)}
          title="命令面板 (⌘K)"
          aria-label="打开命令面板"
        >
          <Command size={18} />
        </button>

        <button
          className="rail-item"
          onClick={toggleTheme}
          title={theme === 'dark' ? '切换到亮色' : '切换到深色'}
          aria-label={theme === 'dark' ? '切换到亮色' : '切换到深色'}
        >
          {theme === 'dark' ? <Sun size={18} /> : <Moon size={18} />}
        </button>

        <button
          className="rail-item"
          onClick={() => logout.mutate()}
          title="退出登录"
          aria-label="退出登录"
        >
          <LogOut size={18} />
        </button>
      </div>

      {/* 模块列表栏：对话/知识库自带列表面板时整栏不渲染，
          比用 hidden 类可靠——组件样式不受 Tailwind 层叠顺序影响。 */}
      {hasOwnSidebar ? null : (
      <div className="module-sidebar">
        <div className="border-b border-border p-3">
          <button
            className="flex w-full items-center gap-2 rounded-md bg-surface-hover px-3 py-2 text-sm text-secondary transition-colors hover:bg-surface-active"
            onClick={() => setCommandPaletteOpen(true)}
          >
            <Search size={14} />
            <span className="flex-1 text-left">搜索...</span>
            <kbd className="kbd">⌘K</kbd>
          </button>
        </div>

        <div className="flex-1 overflow-y-auto p-2">
          <div className="px-3 py-2 text-[11px] font-medium uppercase tracking-wide text-tertiary">
            {activeModule.label}
          </div>

          {pathname === '/' && <QuickLinks onNavigate={navigate} />}
          {pathname === '/settings' || pathname.startsWith('/settings/') ? <SettingsNav /> : null}
          {pathname === '/tasks' && <TaskFilters />}
          {pathname === '/memory' && <MemoryTabs />}
        </div>

        {/* 底部用户信息 */}
        {user && (
          <div className="border-t border-border p-3">
            <div className="flex items-center gap-2 px-2 py-1">
              <div className="flex size-6 items-center justify-center rounded-full bg-accent text-xs font-medium text-white">
                {user.display_name?.[0] ?? user.email[0].toUpperCase()}
              </div>
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm text-primary">
                  {user.display_name ?? user.email}
                </div>
              </div>
            </div>
          </div>
        )}
      </div>
      )}

      {/* 主内容区 */}
      <div className="main-content">
        <Outlet />
      </div>

      {/* 命令面板 */}
      {commandPaletteOpen && (
        <CommandPalette onClose={() => setCommandPaletteOpen(false)} />
      )}
    </div>
  )
}

/**
 * 设置区的分类导航。每个分类是独立子页，用路由切换；当前分类由 NavLink
 * 按路径自动高亮，不再跟随滚动位置。
 */
function SettingsNav() {
  return (
    <div className="space-y-0.5">
      {settingsSections.map((section) => (
        <NavLink
          key={section.key}
          to={section.path}
          className={({ isActive }) =>
            `flex items-center gap-2 rounded-md px-3 py-1.5 text-left text-[13px] transition-colors ${
              isActive
                ? 'bg-surface-active text-primary'
                : 'text-secondary hover:bg-surface-hover hover:text-primary'
            }`
          }
        >
          <section.icon size={15} strokeWidth={1.75} />
          <span>{section.label}</span>
        </NavLink>
      ))}
    </div>
  )
}

function QuickLinks({ onNavigate }: { onNavigate: (path: string) => void }) {
  return (
    <div className="space-y-1">
      <div className="px-3 py-1 text-[11px] text-tertiary">快捷操作</div>
      {[
        { label: '新建对话', icon: MessageSquare, path: '/chat?new=1' },
        { label: '新建笔记', icon: BookOpen, path: '/knowledge?new=note' },
        { label: '新建待办', icon: CheckSquare, path: '/tasks?new=1' },
      ].map((item) => {
        const Icon = item.icon
        return (
          <button
            key={item.label}
            className="flex w-full items-center gap-2 rounded-md px-3 py-1.5 text-sm text-secondary transition-colors hover:bg-surface-hover hover:text-primary"
            onClick={() => onNavigate(item.path)}
          >
            <Icon size={14} />
            <span>{item.label}</span>
          </button>
        )
      })}
    </div>
  )
}

const taskStatusFilters = [
  { value: '', label: '全部' },
  { value: 'open', label: '待办' },
  { value: 'in_progress', label: '进行中' },
  { value: 'done', label: '已完成' },
  { value: 'cancelled', label: '已取消' },
]

function TaskFilters() {
  const [params] = useSearchParams()
  const current = params.get('status') ?? 'open'
  return (
    <div className="space-y-0.5">
      {taskStatusFilters.map((status) => (
        <Link
          key={status.value}
          to={status.value ? `/tasks?status=${status.value}` : '/tasks?status='}
          aria-current={current === status.value ? 'page' : undefined}
          className={`flex items-center rounded-md px-3 py-1.5 text-sm transition-colors ${
            current === status.value
              ? 'bg-surface-active text-primary'
              : 'text-secondary hover:bg-surface-hover hover:text-primary'
          }`}
        >
          {status.label}
        </Link>
      ))}
      <div className="divider" />
      <Link
        to="/tasks?new=1"
        className="flex items-center gap-2 rounded-md px-3 py-1.5 text-sm text-secondary transition-colors hover:bg-surface-hover hover:text-primary"
      >
        <Plus size={14} />
        新建待办
      </Link>
    </div>
  )
}

function MemoryTabs() {
  const [params] = useSearchParams()
  const current = params.get('tab') ?? 'profile'
  return (
    <div className="space-y-0.5">
      {[
        { value: 'profile', label: '个人画像' },
        { value: 'all', label: '全部记忆' },
        { value: 'pending', label: '待确认' },
      ].map((tab) => (
        <Link
          key={tab.value}
          to={`/memory?tab=${tab.value}`}
          aria-current={current === tab.value ? 'page' : undefined}
          className={`flex items-center rounded-md px-3 py-1.5 text-sm transition-colors ${
            current === tab.value
              ? 'bg-surface-active text-primary'
              : 'text-secondary hover:bg-surface-hover hover:text-primary'
          }`}
        >
          {tab.label}
        </Link>
      ))}
    </div>
  )
}
