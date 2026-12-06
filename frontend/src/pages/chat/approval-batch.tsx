import { ChevronLeft, ChevronRight, ShieldCheck } from 'lucide-react'
import { useSyncExternalStore } from 'react'

import type { Approval, BatchDecision, Decision } from '@/api/approvals'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

import { approvalDraftOf, saveApprovalDraft, subscribeLive } from './live'

type Props = {
  items: Approval[]
  deciding: boolean
  error: string
  onSubmit: (decisions: BatchDecision[]) => void
}

const priorityLabels: Record<number, string> = { 1: '高', 2: '中', 3: '低' }
const statusLabels: Record<string, string> = { open: '待处理', in_progress: '进行中', done: '已完成', cancelled: '已取消' }

const remoteStatus: Record<Approval['status'], string> = {
  pending: '等待审批',
  approved: '已批准',
  executing: '正在调用外部服务',
  completed: '外部操作已确认完成',
  rejected: '已拒绝，未执行',
  expired: '审批已过期，未执行',
  failed: '未发送到目标系统',
  unknown: '结果未知，请到目标系统核对，不要直接重试。',
}

export function MCPApprovalDetails({ item }: { item: Approval }) {
  if (!item.mcp_target) return null
  return (
    <div className="flex min-w-0 flex-col gap-1 text-sm">
      <p className="font-medium break-words">{item.mcp_target.connection_name} / {item.mcp_target.tool_name}</p>
      <p className="text-muted-foreground text-xs break-all">{item.mcp_target.endpoint}</p>
      <p className="text-muted-foreground text-xs">{remoteStatus[item.status]}</p>
      {item.mcp_arguments ? <pre aria-label="发送参数" tabIndex={0} className="bg-muted max-h-40 overflow-auto rounded-md p-2 text-xs break-all whitespace-pre-wrap">{item.mcp_arguments}</pre> : null}
    </div>
  )
}

export function ApprovalBatchPanel({ items, deciding, error, onSubmit }: Props) {
  const batchId = items[0].batch_id!
  const draft = useSyncExternalStore(subscribeLive, () => approvalDraftOf(batchId), () => null)
  const selected = Math.min(draft?.selected ?? 0, items.length - 1)
  const item = items[selected]
  const choices = draft?.choices ?? {}
  const accepted = item.batch_status === 'resuming' || item.batch_status === 'retryable'
  const decisionFor = (approval: Approval) => accepted ? approval.decision : choices[approval.id]
  const decisions = items.flatMap((approval) => {
    const decision = decisionFor(approval)
    return decision ? [{ approval_id: approval.id, decision }] : []
  })
  const size = item.batch_size ?? items.length
  const current = decisionFor(item)
  const busy = deciding || item.batch_status === 'resuming'
  const { title, description, priority, status, due_at: dueAt, ids } = item.arguments

  function navigate(index: number) {
    if (index >= 0 && index < items.length) saveApprovalDraft(batchId, { selected: index, choices })
  }

  function choose(decision: Decision) {
    const nextChoices = { ...choices, [item.id]: decision }
    const next = items.findIndex((approval, index) => index > selected && !nextChoices[approval.id])
    const firstUndecided = items.findIndex((approval) => !nextChoices[approval.id])
    saveApprovalDraft(batchId, { selected: next >= 0 ? next : firstUndecided >= 0 ? firstUndecided : selected, choices: nextChoices })
  }

  return (
    <section
      aria-label="待审批操作"
      className="glass-surface border-primary/30 flex flex-col gap-3 p-4"
      onKeyDown={(event) => {
        if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
          event.preventDefault()
          navigate(selected + (event.key === 'ArrowLeft' ? -1 : 1))
        }
      }}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <Badge variant="secondary"><ShieldCheck aria-hidden="true" />{accepted ? '已提交审批' : '待审批'}</Badge>
          <span aria-live="polite" className="text-muted-foreground text-xs">已决定 {decisions.length}/{size}</span>
        </div>
        {size > 1 ? (
          <div className="flex items-center gap-1">
            <Button variant="ghost" size="icon" type="button" aria-label="上一项" disabled={selected === 0} onClick={() => navigate(selected - 1)}>
              <ChevronLeft aria-hidden="true" />
            </Button>
            <span aria-live="polite" className="text-muted-foreground px-1 text-xs tabular-nums">{selected + 1} / {size}</span>
            <Button variant="ghost" size="icon" type="button" aria-label="下一项" disabled={selected === items.length - 1} onClick={() => navigate(selected + 1)}>
              <ChevronRight aria-hidden="true" />
            </Button>
          </div>
        ) : null}
      </div>
      <div aria-live="polite" className="flex min-w-0 flex-col gap-1">
        <p className="break-words text-sm font-medium">{item.summary}</p>
        {item.mcp_target ? <MCPApprovalDetails item={item} /> : (
        <div className="text-muted-foreground max-h-28 overflow-auto break-words text-xs">
          {typeof title === 'string' && item.tool_name === 'update_todo' ? <p>新标题：{title}</p> : null}
          {typeof description === 'string' && description ? <p className="whitespace-pre-wrap">说明：{description}</p> : null}
          {typeof status === 'string' && statusLabels[status] ? <p>状态：{statusLabels[status]}</p> : null}
          {typeof priority === 'number' && priorityLabels[priority] ? <p>优先级：{priorityLabels[priority]}</p> : null}
          {typeof dueAt === 'string' ? <p>截止：{new Date(dueAt).toLocaleString('zh-CN')}</p> : null}
          {Array.isArray(ids) && ids.length ? <p>待办编号：{ids.map(String).join('、')}</p> : null}
        </div>
        )}
      </div>
      {error ? <Alert>{error}</Alert> : null}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" size="sm" variant={current === 'approve' ? 'secondary' : 'outline'} aria-pressed={current === 'approve'} disabled={busy || accepted} onClick={() => choose('approve')}>批准</Button>
        <Button type="button" size="sm" variant={current === 'reject' ? 'secondary' : 'outline'} aria-pressed={current === 'reject'} disabled={busy || accepted} onClick={() => choose('reject')}>拒绝</Button>
        <Button type="button" size="sm" className="ml-auto" disabled={busy || decisions.length !== size} onClick={() => onSubmit(decisions)}>
          {busy ? '处理中…' : accepted ? '继续处理' : '提交审批并继续'}
        </Button>
      </div>
    </section>
  )
}
