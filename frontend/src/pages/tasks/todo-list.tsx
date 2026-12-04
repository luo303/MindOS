import { Check, Pencil, Trash2 } from 'lucide-react'

import type { Todo, TodoStatus } from '@/api/todos'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'

import { priorityLabels, statusLabels } from './todo-format'

function formatDue(iso: string): string {
  return new Date(iso).toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  })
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
  onBatchDelete,
  onStatusChange,
  onEdit,
  onDelete,
}: Props) {
  const allSelected = items.length > 0 && selectedCount === items.length

  return (
    <>
      <div className="flex flex-wrap items-center gap-3">
        <label className="text-muted-foreground flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={allSelected}
            onChange={onToggleAll}
            aria-label="全选待办"
            className="accent-primary size-4"
          />
          全选
        </label>
        {selectedCount > 0 ? (
          <Button variant="destructive" size="sm" onClick={onBatchDelete}>
            <Trash2 aria-hidden="true" />
            批量删除（{selectedCount}）
          </Button>
        ) : null}
      </div>
      <ul className="space-y-2">
        {items.map((todo) => {
          const isDone = todo.status === 'done'
          return (
            <li key={todo.id}>
              <Card className="py-0">
                <CardContent className="flex flex-wrap items-start gap-3 px-4 py-3 sm:px-5">
                  <input
                    type="checkbox"
                    aria-label={`选择待办：${todo.title}`}
                    checked={selected.has(todo.id)}
                    onChange={() => onToggle(todo.id)}
                    className="accent-primary mt-0.5 size-4 shrink-0"
                  />
                  <button
                    type="button"
                    aria-label={isDone ? '标记为未完成' : '标记为完成'}
                    className={
                      isDone
                        ? 'bg-primary text-primary-foreground mt-0.5 flex size-5 shrink-0 items-center justify-center rounded border'
                        : 'border-input mt-0.5 flex size-5 shrink-0 items-center justify-center rounded border'
                    }
                    onClick={() => onStatusChange(todo.id, isDone ? 'open' : 'done')}
                    disabled={changingStatus}
                  >
                    {isDone ? <Check className="size-3" aria-hidden="true" /> : null}
                  </button>

                  <div className="min-w-0 flex-1 basis-36 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span
                        className={
                          isDone
                            ? 'text-muted-foreground text-sm line-through'
                            : 'text-sm font-medium'
                        }
                      >
                        {todo.title}
                      </span>
                      <Badge variant="outline">{priorityLabels[todo.priority] ?? '中'}</Badge>
                      <Badge variant="secondary">{statusLabels[todo.status]}</Badge>
                      {todo.source === 'ai' ? <Badge>AI 创建</Badge> : null}
                    </div>
                    {todo.description ? (
                      <p className="text-muted-foreground text-xs whitespace-pre-wrap">{todo.description}</p>
                    ) : null}
                    {todo.due_at ? <p className="text-muted-foreground text-xs">截止：{formatDue(todo.due_at)}</p> : null}
                  </div>

                  <div className="ml-auto flex shrink-0 gap-1">
                    <Button
                      variant="ghost"
                      size="icon"
                      aria-label="编辑待办"
                      onClick={() => onEdit(todo)}
                    >
                      <Pencil aria-hidden="true" />
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon"
                      aria-label="删除待办"
                      onClick={() => onDelete(todo)}
                    >
                      <Trash2 aria-hidden="true" />
                    </Button>
                  </div>
                </CardContent>
              </Card>
            </li>
          )
        })}
      </ul>
    </>
  )
}
