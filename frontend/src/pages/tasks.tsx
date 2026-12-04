import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { useState } from 'react'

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
import { PageHeader } from '@/components/page-header'
import { Button } from '@/components/ui/button'
import { Drawer } from '@/components/ui/drawer'
import { Select } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'

import { TodoEditor } from './tasks/todo-editor'
import { statusOptions } from './tasks/todo-format'
import { TodoList } from './tasks/todo-list'

type TodoDialog =
  | { kind: 'create' }
  | { kind: 'edit'; todo: Todo }
  | { kind: 'delete'; todo: Todo }
  | { kind: 'batch-delete'; ids: number[] }

export function TasksPage() {
  const queryClient = useQueryClient()
  const [status, setStatus] = useState('open')
  const [selected, setSelected] = useState<Set<number>>(() => new Set())
  const [dialog, setDialog] = useState<TodoDialog | null>(null)
  const isEditorOpen = dialog?.kind === 'create' || dialog?.kind === 'edit'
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
    onSuccess: () => {
      setDialog(null)
      void invalidate()
    },
  })

  const statusMutation = useMutation({
    mutationFn: ({ id, next }: { id: number; next: TodoStatus }) => updateTodo(id, { status: next }),
    onSuccess: () => void invalidate(),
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
      void invalidate()
    },
  })

  const batchDeleteMutation = useMutation({
    mutationFn: deleteTodos,
    onSuccess: () => {
      setDialog(null)
      setSelected(new Set())
      void invalidate()
    },
  })

  function handleOpenEditor(todo?: Todo) {
    if (dialog) {
      return
    }
    saveMutation.reset()
    setDialog(todo ? { kind: 'edit', todo } : { kind: 'create' })
  }

  function handleOpenDelete(todo: Todo) {
    if (dialog) {
      return
    }
    deleteMutation.reset()
    setDialog({ kind: 'delete', todo })
  }

  function handleOpenBatchDelete() {
    if (dialog || selectedIDs.length === 0) {
      return
    }
    batchDeleteMutation.reset()
    setDialog({ kind: 'batch-delete', ids: selectedIDs })
  }

  function handleCloseDialog() {
    if (!saveMutation.isPending && !deleteMutation.isPending && !batchDeleteMutation.isPending) {
      setDialog(null)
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
    <div className="mx-auto flex w-full max-w-4xl flex-col gap-6">
      <PageHeader
        title="任务"
        actions={
          <div className="flex items-center gap-2">
            <Select
              ariaLabel="筛选状态"
              value={status}
              options={statusOptions}
              onChange={(next) => {
                setStatus(next)
                setSelected(new Set())
              }}
              className="h-9 px-3 text-sm"
            />
            <Button size="sm" onClick={() => handleOpenEditor()}>
              <Plus aria-hidden="true" />
              新建待办
            </Button>
          </div>
        }
      />

      {listQuery.isPending ? (
        <div className="space-y-2">
          <Skeleton className="h-20 w-full" />
          <Skeleton className="h-20 w-full" />
        </div>
      ) : listQuery.error ? (
        <ErrorState
          title="读取待办失败"
          description={describeError(listQuery.error)}
          onRetry={() => void listQuery.refetch()}
          retrying={listQuery.isFetching}
        />
      ) : items.length === 0 ? (
        <div className="glass-surface">
          <EmptyState title={status ? '没有符合条件的待办' : '还没有待办'} />
        </div>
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

      <Drawer open={isEditorOpen} title={editingTodo ? '编辑待办' : '新建待办'} onClose={handleCloseDialog}>
        <TodoEditor
          key={editingTodo ? `edit-${editingTodo.id}` : 'create'}
          todo={editingTodo}
          saving={saveMutation.isPending}
          error={saveMutation.error}
          onCancel={handleCloseDialog}
          onSubmit={(input) => saveMutation.mutate({ id: editingTodo?.id ?? null, input })}
        />
      </Drawer>

      {deletingTodo ? (
        <DeleteConfirmDialog
          title="删除待办"
          targetName={deletingTodo.title}
          pending={deleteMutation.isPending}
          error={deleteMutation.error}
          onCancel={handleCloseDialog}
          onConfirm={() => deleteMutation.mutate(deletingTodo.id)}
        />
      ) : null}

      {deletingIDs.length > 0 ? (
        <DeleteConfirmDialog
          title="批量删除待办"
          targetName={`选中的 ${deletingIDs.length} 条待办`}
          pending={batchDeleteMutation.isPending}
          error={batchDeleteMutation.error}
          onCancel={handleCloseDialog}
          onConfirm={() => batchDeleteMutation.mutate(deletingIDs)}
        />
      ) : null}
    </div>
  )
}
