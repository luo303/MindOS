import { Activity, Bot, Cable, SlidersHorizontal, type LucideIcon } from 'lucide-react'

export type SettingsSectionDef = {
  key: 'models' | 'mcp' | 'status' | 'runtime'
  path: string
  label: string
  icon: LucideIcon
}

/**
 * 设置分类的唯一来源：左侧模块导航与窄屏顶部标签共用。
 * 新增分类时先在这里加一条，再建页面并挂到 router.tsx 的子路由。
 */
export const settingsSections: readonly SettingsSectionDef[] = [
  { key: 'models', path: '/settings/models', label: '对话模型', icon: Bot },
  { key: 'mcp', path: '/settings/mcp', label: 'MCP 连接', icon: Cable },
  { key: 'status', path: '/settings/status', label: '系统状态', icon: Activity },
  { key: 'runtime', path: '/settings/runtime', label: '运行配置', icon: SlidersHorizontal },
]
