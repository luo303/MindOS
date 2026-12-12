import {
  BookOpen,
  Brain,
  LayoutDashboard,
  ListChecks,
  MessageSquare,
  Settings,
  type LucideIcon,
} from 'lucide-react'

export type ModuleKey = 'dashboard' | 'chat' | 'knowledge' | 'memory' | 'tasks' | 'settings'

export type ModuleDef = {
  key: ModuleKey
  path: string
  label: string
  icon: LucideIcon
  shortcut: string
}

/**
 * 图标栏、模块侧栏标题和快捷键提示的唯一来源。
 * 新增页面时先在这里加一条，再建页面并挂到 router.tsx。
 */
export const modules: readonly ModuleDef[] = [
  {
    key: 'dashboard',
    path: '/',
    label: '工作台',
    icon: LayoutDashboard,
    shortcut: 'g d',
  },
  {
    key: 'chat',
    path: '/chat',
    label: '对话',
    icon: MessageSquare,
    shortcut: 'g c',
  },
  {
    key: 'knowledge',
    path: '/knowledge',
    label: '知识库',
    icon: BookOpen,
    shortcut: 'g k',
  },
  {
    key: 'memory',
    path: '/memory',
    label: '记忆',
    icon: Brain,
    shortcut: 'g m',
  },
  {
    key: 'tasks',
    path: '/tasks',
    label: '待办',
    icon: ListChecks,
    shortcut: 'g t',
  },
  {
    key: 'settings',
    path: '/settings',
    label: '设置',
    icon: Settings,
    shortcut: 'g s',
  },
]
