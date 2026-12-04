import type { TodoStatus } from '@/api/todos'

export const priorityLabels: Record<number, string> = { 1: '高', 2: '中', 3: '低' }
export const priorityOptions = Object.entries(priorityLabels).map(([value, label]) => ({ value, label }))

export const statusLabels: Record<TodoStatus, string> = {
  open: '待办',
  in_progress: '进行中',
  done: '已完成',
  cancelled: '已取消',
}
export const statusOptions = [
  { value: '', label: '全部' },
  ...Object.entries(statusLabels).map(([value, label]) => ({ value, label })),
]
