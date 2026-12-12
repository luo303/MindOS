import { Check, Pencil, Trash2 } from 'lucide-react'

import type { Todo, TodoStatus } from '@/api/todos'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

import { priorityLabels, statusLabels } from './todo-format'

function formatDue(iso: string): string {
  return new Date(iso).toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  })
}

const priorityVariant: Record<number, 'danger' | 'warning' | 'default'> = {
  1: 'danger',
  2: 'warning',
  3: 'default',
}

type Props = {
  items: Todo[]
  selected: Set<number>
  selectedCount: number
  changingStatus: boolean
  onToggleAll: () => void
  onToggle: (id: number) => void
  onBatchDelete: () => void
  onStatusChange: (id: number, next: TodoStatus) => void
  onEdit: (todo: Todo) => void
  onDelete: (todo: Todo) => void
}

export function TodoList({
  items,
  selected,
  selectedCount,
  changingStatus,
  onToggleAll,
  onToggle,
  onStatusChange,
  onEdit,
  onDelete,
}: Props) {
  const allSelected = items.length > 0 && selectedCount === items.length

  return (
    <div>
      <div className="flex items-center gap-2 border-b border-border px-2 pb-2">
        <input
          type="checkbox"
          checked={allSelected}
          onChange={onToggleAll}
          aria-label="全选待办"
          className="size-3.5 accent-[var(--accent)]"
        />
        <span className="text-[11px] text-tertiary">全选</span>
      </div>

      <ul>
        {items.map((todo) => {
          const isDone = todo.status === 'done'
          return (
            <li
              key={todo.id}
              className="group flex items-start gap-2.5 border-b border-border px-2 py-2.5 transition-colors hover:bg-surface-hover"
            >
              <input
                type="checkbox"
                aria-label={`选择待办：${todo.title}`}
                checked={selected.has(todo.id)}
                onChange={() => onToggle(todo.id)}
                className="mt-1 size-3.5 shrink-0 accent-[var(--accent)] opacity-0 transition-opacity group-hover:opacity-100 focus:opacity-100 data-[checked=true]:opacity-100"
                data-checked={selected.has(todo.id)}
              />
              <button
                type="button"
                aria-label={isDone ? '标记为未完成' : '标记为完成'}
                className={
                  'mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border transition-colors ' +
                  (isDone
                    ? 'border-accent bg-accent text-white'
                    : 'border-border-hover hover:border-accent')
                }
                onClick={() => onStatusChange(todo.id, isDone ? 'open' : 'done')}
                disabled={changingStatus}
              >
                {isDone ? <Check className="size-2.5" aria-hidden="true" /> : null}
              </button>

              <div className="min-w-0 flex-1 space-y-0.5">
                <div className="flex flex-wrap items-center gap-2">
                  <span className={isDone ? 'text-sm text-tertiary line-through' : 'text-sm text-primary'}>
                    {todo.title}
                  </span>
                  <Badge variant={priorityVariant[todo.priority] ?? 'default'}>
                    {priorityLabels[todo.priority] ?? '中'}
                  </Badge>
                  <Badge variant="outline">{statusLabels[todo.status]}</Badge>
                  {todo.source === 'ai' ? <Badge variant="info">AI 创建</Badge> : null}
                </div>
                {todo.description ? (
                  <p className="text-xs whitespace-pre-wrap text-secondary">{todo.description}</p>
                ) : null}
                {todo.due_at ? <p className="text-[11px] text-tertiary">截止：{formatDue(todo.due_at)}</p> : null}
              </div>

              <div className="flex shrink-0 gap-0.5 opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100">
                <Button variant="ghost" size="icon" aria-label="编辑待办" onClick={() => onEdit(todo)}>
                  <Pencil aria-hidden="true" />
                </Button>
                <Button variant="ghost" size="icon" aria-label="删除待办" onClick={() => onDelete(todo)}>
                  <Trash2 aria-hidden="true" />
                </Button>
              </div>
            </li>
          )
        })}
      </ul>
    </div>
  )
}
