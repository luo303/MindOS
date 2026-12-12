import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import {
  LayoutDashboard,
  MessageSquare,
  BookOpen,
  Brain,
  CheckSquare,
  Settings,
  Plus,
  Moon,
  Search,
} from 'lucide-react'
import { useTheme } from '@/app/theme-context'

type Command = {
  id: string
  label: string
  icon: React.ComponentType<{ size?: number }>
  action: () => void
  shortcut?: string
  keywords: string[]
}

export function CommandPalette({ onClose }: { onClose: () => void }) {
  const [query, setQuery] = useState('')
  const [selectedIndex, setSelectedIndex] = useState(0)
  const inputRef = useRef<HTMLInputElement>(null)
  const navigate = useNavigate()
  const { toggle: toggleTheme } = useTheme()

  const commands: Command[] = [
    // 导航
    { id: 'nav-dashboard', label: '前往工作台', icon: LayoutDashboard, action: () => { navigate('/'); onClose() }, shortcut: 'g d', keywords: ['工作台', 'dashboard', '首页'] },
    { id: 'nav-chat', label: '前往对话', icon: MessageSquare, action: () => { navigate('/chat'); onClose() }, shortcut: 'g c', keywords: ['对话', 'chat', '聊天'] },
    { id: 'nav-knowledge', label: '前往知识库', icon: BookOpen, action: () => { navigate('/knowledge'); onClose() }, shortcut: 'g k', keywords: ['知识', 'knowledge', '文档'] },
    { id: 'nav-memory', label: '前往记忆', icon: Brain, action: () => { navigate('/memory'); onClose() }, shortcut: 'g m', keywords: ['记忆', 'memory'] },
    { id: 'nav-tasks', label: '前往待办', icon: CheckSquare, action: () => { navigate('/tasks'); onClose() }, shortcut: 'g t', keywords: ['待办', 'tasks', '任务'] },
    { id: 'nav-settings', label: '前往设置', icon: Settings, action: () => { navigate('/settings'); onClose() }, shortcut: 'g s', keywords: ['设置', 'settings'] },
    // 创建
    { id: 'create-chat', label: '新建对话', icon: Plus, action: () => { navigate('/chat?new=1'); onClose() }, keywords: ['新建', '对话', 'new', 'chat'] },
    { id: 'create-note', label: '新建笔记', icon: Plus, action: () => { navigate('/knowledge?new=note'); onClose() }, keywords: ['新建', '笔记', 'new', 'note'] },
    { id: 'create-todo', label: '新建待办', icon: Plus, action: () => { navigate('/tasks?new=1'); onClose() }, keywords: ['新建', '待办', 'new', 'todo'] },
    // 操作
    { id: 'action-theme', label: '切换主题', icon: Moon, action: () => { toggleTheme(); onClose() }, keywords: ['主题', 'theme', '深色', '亮色'] },
  ]

  const filteredCommands = query
    ? commands.filter((cmd) =>
        cmd.keywords.some((kw) => kw.toLowerCase().includes(query.toLowerCase())) ||
        cmd.label.toLowerCase().includes(query.toLowerCase())
      )
    : commands

  useEffect(() => {
    inputRef.current?.focus()
  }, [])

  const handleKeyDown = (event: React.KeyboardEvent) => {
    if (event.key === 'Escape') {
      onClose()
    } else if (event.key === 'ArrowDown') {
      event.preventDefault()
      setSelectedIndex((i) => Math.min(i + 1, filteredCommands.length - 1))
    } else if (event.key === 'ArrowUp') {
      event.preventDefault()
      setSelectedIndex((i) => Math.max(i - 1, 0))
    } else if (event.key === 'Enter' && filteredCommands[selectedIndex]) {
      event.preventDefault()
      filteredCommands[selectedIndex].action()
    }
  }

  return (
    <div className="command-palette-overlay" onClick={onClose}>
      <div className="command-palette" onClick={(e) => e.stopPropagation()}>
        <input
          ref={inputRef}
          className="command-input"
          placeholder="搜索命令..."
          value={query}
          onChange={(e) => {
            setQuery(e.target.value)
            // 查询变化后用新列表的第一项作为选中项，避免旧索引越界。
            setSelectedIndex(0)
          }}
          onKeyDown={handleKeyDown}
        />

        <div className="command-list">
          {filteredCommands.length === 0 ? (
            <div className="empty-state py-8">
              <Search size={32} className="empty-state-icon" />
              <div className="empty-state-description">没有找到匹配的命令</div>
            </div>
          ) : (
            filteredCommands.map((cmd, index) => {
              const Icon = cmd.icon
              return (
                <div
                  key={cmd.id}
                  className={`command-item ${index === selectedIndex ? 'selected' : ''}`}
                  onClick={cmd.action}
                  onMouseEnter={() => setSelectedIndex(index)}
                >
                  <div className="command-item-icon">
                    <Icon size={16} />
                  </div>
                  <div className="command-item-label">{cmd.label}</div>
                  {cmd.shortcut && (
                    <div className="command-item-shortcut">
                      {cmd.shortcut.split(' ').map((key, i) => (
                        <kbd key={i} className="kbd">{key}</kbd>
                      ))}
                    </div>
                  )}
                </div>
              )
            })
          )}
        </div>
      </div>
    </div>
  )
}
