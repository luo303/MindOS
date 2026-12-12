import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { useSearchParams } from 'react-router'

import {
  createTodo,
  deleteTodos,
  deleteTodo,
  fetchTodos,
  todoKeys,
  updateTodo,
  type CreateTodoInput,
  type Todo,
  type TodoStatus,
} from '@/api/todos'
import { describeError } from '@/api/errors'
import { DeleteConfirmDialog } from '@/components/delete-confirm-dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { Drawer } from '@/components/ui/drawer'
import { Skeleton } from '@/components/ui/skeleton'
import { useToast } from '@/lib/toast'

import { TodoEditor } from './tasks/todo-editor'
import { TodoList } from './tasks/todo-list'

type TodoDialog =
  | { kind: 'create' }
  | { kind: 'edit'; todo: Todo }
  | { kind: 'delete'; todo: Todo }
  | { kind: 'batch-delete'; ids: number[] }

const statusTabs: Array<{ value: string; label: string }> = [
  { value: '', label: '全部' },
  { value: 'open', label: '待办' },
  { value: 'in_progress', label: '进行中' },
  { value: 'done', label: '已完成' },
  { value: 'cancelled', label: '已取消' },
]

export function TasksPage() {
  const queryClient = useQueryClient()
  const notify = useToast()
  const [params, setParams] = useSearchParams()
  // 状态由 URL 决定：侧栏筛选与页内标签共用同一份真值。
  const status = params.get('status') ?? 'open'
  const [selected, setSelected] = useState<Set<number>>(() => new Set())
  const [dialog, setDialog] = useState<TodoDialog | null>(null)
  // ?new=1 从侧栏/命令面板直接打开新建抽屉。参数本身就是"打开"的真值，
  // 关闭时再把它消费掉，避免用 effect 同步 state 造成额外渲染。
  const createRequested = params.get('new') === '1'

  function clearCreateRequest() {
    if (!createRequested) return
    const next = new URLSearchParams(params)
    next.delete('new')
    setParams(next, { replace: true })
  }

  const isEditorOpen = createRequested || dialog?.kind === 'create' || dialog?.kind === 'edit'
  const editingTodo = dialog?.kind === 'edit' ? dialog.todo : null
  const deletingTodo = dialog?.kind === 'delete' ? dialog.todo : null
  const deletingIDs = dialog?.kind === 'batch-delete' ? dialog.ids : []

  const listQuery = useQuery({
    queryKey: todoKeys.list(status),
    queryFn: ({ signal }) => fetchTodos(status, signal),
  })

  const invalidate = () => queryClient.invalidateQueries({ queryKey: todoKeys.all })

  const saveMutation = useMutation({
    mutationFn: ({ id, input }: { id: number | null; input: CreateTodoInput }) =>
      id === null ? createTodo(input) : updateTodo(id, input),
    onSuccess: (_result, variables) => {
      setDialog(null)
      clearCreateRequest()
      notify(variables.id === null ? '待办已创建' : '待办已更新')
      void invalidate()
    },
    onError: (error) => notify(`保存待办失败：${describeError(error)}`, 'error'),
  })

  const statusMutation = useMutation({
    mutationFn: ({ id, next }: { id: number; next: TodoStatus }) => updateTodo(id, { status: next }),
    onSuccess: () => {
      notify('待办状态已更新')
      void invalidate()
    },
    onError: (error) => notify(`更新待办状态失败：${describeError(error)}`, 'error'),
  })

  const deleteMutation = useMutation({
    mutationFn: deleteTodo,
    onSuccess: (_result, id) => {
      setDialog(null)
      setSelected((prev) => {
        const next = new Set(prev)
        next.delete(id)
        return next
      })
      notify('待办已删除')
      void invalidate()
    },
    onError: (error) => notify(`删除待办失败：${describeError(error)}`, 'error'),
  })

  const batchDeleteMutation = useMutation({
    mutationFn: deleteTodos,
    onSuccess: (_result, ids) => {
      setDialog(null)
      setSelected(new Set())
      notify(`已删除 ${ids.length} 条待办`)
      void invalidate()
    },
    onError: (error) => notify(`批量删除待办失败：${describeError(error)}`, 'error'),
  })

  function handleOpenEditor(todo?: Todo) {
    if (dialog) {
      return
    }
    saveMutation.reset()
    clearCreateRequest()
    setDialog(todo ? { kind: 'edit', todo } : { kind: 'create' })
  }

  function handleOpenDelete(todo: Todo) {
    if (dialog || createRequested) {
      return
    }
    deleteMutation.reset()
    setDialog({ kind: 'delete', todo })
  }

  function handleOpenBatchDelete() {
    if (dialog || createRequested || selectedIDs.length === 0) {
      return
    }
    batchDeleteMutation.reset()
    setDialog({ kind: 'batch-delete', ids: selectedIDs })
  }

  function handleCloseDialog() {
    if (!saveMutation.isPending && !deleteMutation.isPending && !batchDeleteMutation.isPending) {
      setDialog(null)
      clearCreateRequest()
    }
  }

  const items = listQuery.data ?? []
  const selectedIDs = items.filter((todo) => selected.has(todo.id)).map((todo) => todo.id)

  function handleToggleSelected(id: number) {
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(id)) {
        next.delete(id)
      } else {
        next.add(id)
      }
      return next
    })
  }

  function handleToggleAll() {
    setSelected(items.length > 0 && selectedIDs.length === items.length ? new Set() : new Set(items.map((todo) => todo.id)))
  }

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-12 shrink-0 items-center gap-3 border-b border-border px-4">
        <h1 className="text-sm font-semibold text-primary">待办</h1>
        <span className="text-[11px] tabular-nums text-tertiary">{items.length}</span>
        <div className="flex-1" />
        <Button size="sm" onClick={() => handleOpenEditor()}>
          <Plus aria-hidden="true" />
          新建待办
        </Button>
      </div>

      {/* 状态标签：桌面端侧栏已有同一组筛选，窄屏（侧栏隐藏）才显示。 */}
      <div className="flex shrink-0 items-center gap-1 border-b border-border px-3 md:hidden">
        {statusTabs.map((tab) => (
          <button
            key={tab.value}
            type="button"
            className={
              'relative px-2.5 py-2 text-xs transition-colors ' +
              (status === tab.value
                ? 'font-medium text-primary'
                : 'text-secondary hover:text-primary')
            }
            onClick={() => {
              const next = new URLSearchParams(params)
              if (tab.value) {
                next.set('status', tab.value)
              } else {
                next.set('status', '')
              }
              setParams(next, { replace: true })
              setSelected(new Set())
            }}
          >
            {tab.label}
            {status === tab.value ? (
              <span className="absolute inset-x-2 -bottom-px h-0.5 rounded-full bg-accent" aria-hidden="true" />
            ) : null}
          </button>
        ))}
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto w-full max-w-4xl p-4">
          {selectedIDs.length > 0 ? (
            <div className="mb-3 flex items-center gap-3 rounded-md border border-border bg-surface px-3 py-1.5">
              <span className="text-xs text-secondary">已选 {selectedIDs.length} 项</span>
              <Button variant="ghost" size="sm" className="text-danger" onClick={handleOpenBatchDelete}>
                <Trash2 aria-hidden="true" />
                批量删除
              </Button>
              <Button variant="ghost" size="sm" onClick={() => setSelected(new Set())}>
                取消选择
              </Button>
            </div>
          ) : null}

          {listQuery.isPending ? (
            <div className="space-y-2">
              <Skeleton className="h-10 w-full" />
              <Skeleton className="h-10 w-full" />
              <Skeleton className="h-10 w-5/6" />
            </div>
          ) : listQuery.error ? (
            <ErrorState
              title="读取待办失败"
              description={describeError(listQuery.error)}
              onRetry={() => void listQuery.refetch()}
              retrying={listQuery.isFetching}
            />
          ) : items.length === 0 ? (
            <EmptyState
              title={status ? '没有符合条件的待办' : '还没有待办'}
              description={status ? undefined : '新建一条待办，或让 Lore 在对话中帮你安排。'}
              action={
                <Button size="sm" variant="outline" onClick={() => handleOpenEditor()}>
                  <Plus aria-hidden="true" />
                  新建待办
                </Button>
              }
            />
          ) : (
            <TodoList
              items={items}
              selected={selected}
              selectedCount={selectedIDs.length}
              changingStatus={statusMutation.isPending}
              onToggleAll={handleToggleAll}
              onToggle={handleToggleSelected}
              onBatchDelete={handleOpenBatchDelete}
              onStatusChange={(id, next) => statusMutation.mutate({ id, next })}
              onEdit={handleOpenEditor}
              onDelete={handleOpenDelete}
            />
          )}
        </div>
      </div>

      <Drawer open={isEditorOpen} title={editingTodo ? '编辑待办' : '新建待办'} onClose={handleCloseDialog}>
        <TodoEditor
          key={editingTodo ? `edit-${editingTodo.id}` : 'create'}
          todo={editingTodo}
          saving={saveMutation.isPending}
          onCancel={handleCloseDialog}
          onSubmit={(input) => saveMutation.mutate({ id: editingTodo?.id ?? null, input })}
        />
      </Drawer>

      {deletingTodo ? (
        <DeleteConfirmDialog
          title="删除待办"
          targetName={deletingTodo.title}
          pending={deleteMutation.isPending}
          onCancel={handleCloseDialog}
          onConfirm={() => deleteMutation.mutate(deletingTodo.id)}
        />
      ) : null}

      {deletingIDs.length > 0 ? (
        <DeleteConfirmDialog
          title="批量删除待办"
          targetName={`选中的 ${deletingIDs.length} 条待办`}
          pending={batchDeleteMutation.isPending}
          onCancel={handleCloseDialog}
          onConfirm={() => batchDeleteMutation.mutate(deletingIDs)}
        />
      ) : null}
    </div>
  )
}
