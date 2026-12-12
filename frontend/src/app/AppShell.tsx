import { useEffect, useState } from 'react'
import { Link, Outlet, useLocation, useNavigate, useSearchParams } from 'react-router'
import {
  Activity,
  Bot,
  Cable,
  MessageSquare,
  BookOpen,
  CheckSquare,
  Search,
  Plus,
  Moon,
  Sun,
  LogOut,
  Command,
  SlidersHorizontal,
} from 'lucide-react'

import { useLogout, useMe } from '@/app/auth'
import { modules } from '@/app/modules'
import { useTheme } from '@/app/theme-context'
import { CommandPalette } from '@/app/command-palette'
import { useKeyboardShortcuts } from '@/app/use-keyboard-shortcuts'

/** 设置页的四个区块，顺序与页面里的排列一致。 */
const navSections = [
  { id: 'settings-models', label: '对话模型', icon: Bot },
  { id: 'settings-mcp', label: 'MCP 连接', icon: Cable },
  { id: 'settings-status', label: '系统状态', icon: Activity },
  { id: 'settings-runtime', label: '运行配置', icon: SlidersHorizontal },
]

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

  const activeModule = modules.find((m) => m.path === pathname) ?? modules[0]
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
            const isActive = pathname === module.path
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
          {pathname === '/settings' && <SettingsNav />}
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
 * 设置页的分类导航。四个分类是同一页里的四个区块，所以用锚点滚动而不是路由；
 * 当前分类跟随滚动位置，读者才知道自己在哪里。
 */
function SettingsNav() {
  const [active, setActive] = useState(navSections[0].id)

  useEffect(() => {
    // 滚动容器由路由内容（设置页 SettingsLayout）渲染，刚 mount 时可能还没出现在 DOM：
    // 先直接查一次，找不到再用 MutationObserver 等它出现，出现后再挂 scroll 监听。
    let cleanup = () => {}
    const attach = (): boolean => {
      const scroller = document.querySelector<HTMLElement>('[data-settings-scroll]')
      if (!scroller) return false
      const update = () => {
        // 判定线在滚动容器顶之下 24px：命中跨过 scroll-mt-6 的停靠位，又留一点余量。
        const line = scroller.getBoundingClientRect().top + 24
        let current = navSections[0].id
        for (const section of navSections) {
          const el = document.getElementById(section.id)
          if (el && el.getBoundingClientRect().top <= line) {
            current = section.id
          }
        }
        setActive(current)
      }
      update()
      scroller.addEventListener('scroll', update, { passive: true })
      cleanup = () => scroller.removeEventListener('scroll', update)
      return true
    }

    if (attach()) return cleanup

    const observer = new MutationObserver(() => {
      if (attach()) {
        observer.disconnect()
      }
    })
    observer.observe(document.body, { childList: true, subtree: true })
    return () => {
      observer.disconnect()
      cleanup()
    }
  }, [])

  return (
    <div className="space-y-0.5">
      {navSections.map((section) => (
        <button
          key={section.id}
          type="button"
          aria-current={active === section.id ? 'location' : undefined}
          onClick={() => document.getElementById(section.id)?.scrollIntoView({ behavior: 'smooth', block: 'start' })}
          className={`flex w-full items-center gap-2 rounded-md px-3 py-1.5 text-left text-[13px] transition-colors ${
            active === section.id
              ? 'bg-surface-active text-primary'
              : 'text-secondary hover:bg-surface-hover hover:text-primary'
          }`}
        >
          <section.icon size={15} strokeWidth={1.75} />
          <span>{section.label}</span>
        </button>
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
