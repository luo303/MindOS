import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'

import { describeError } from '@/api/errors'
import { decideMemoryCandidate, memoryKeys, type MemoryCandidate } from '@/api/memory'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { useToast } from '@/lib/toast'

import { categoryLabel, memorySourceLink, preferenceValueLabel } from './preferences'

export function MemoryCandidateCard({ item, currentValue, inChat = false }: {
  item: MemoryCandidate
  currentValue?: string
  inChat?: boolean
}) {
  const queryClient = useQueryClient()
  const notify = useToast()
  const [editing, setEditing] = useState(false)
  const [value, setValue] = useState(item.value)
  const decision = useMutation({
    mutationFn: (change: { action: 'accept' | 'reject'; value?: string }) =>
      decideMemoryCandidate(item.id, change.action, change.value),
    onSuccess: async (_result, change) => {
      notify(change.action === 'accept' ? '已保存为记忆' : '已拒绝记忆建议')
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: memoryKeys.candidates }),
        queryClient.invalidateQueries({ queryKey: memoryKeys.preferences }),
      ])
    },
  })

  return (
    <article className="bg-card border-border space-y-3 rounded-xl border p-4" aria-label="记忆建议">
      <div>
        <p className="text-muted-foreground text-xs">{categoryLabel(item.category)} · {item.action === 'update' ? '更新记忆' : '新增记忆'}</p>
        <p className="mt-1 text-sm font-medium">
          {currentValue ? `${preferenceValueLabel(item.key, currentValue)} → ` : ''}
          {preferenceValueLabel(item.key, item.value)}
        </p>
      </div>
      {item.scope || item.expires_at ? <p className="text-muted-foreground text-xs">{item.scope || '全局'}{item.expires_at ? ` · 至 ${new Date(item.expires_at).toLocaleDateString()}` : ''}</p> : null}
      {!inChat ? (
        <blockquote className="text-muted-foreground border-border border-l-2 pl-3 text-sm break-words">
          {item.evidence}
          <Link className="text-foreground ml-2 underline underline-offset-2" to={memorySourceLink(item.conversation_id, item.message_id)}>
            查看来源
          </Link>
        </blockquote>
      ) : null}
      {editing ? (
        <Textarea aria-label="建议值" value={value} maxLength={500} onChange={(event) => setValue(event.target.value)} disabled={decision.isPending} />
      ) : null}
      {decision.error ? <Alert>{describeError(decision.error)}</Alert> : null}
      <div className="flex flex-wrap gap-2">
        <Button size="sm" disabled={decision.isPending || (editing && !value.trim())} onClick={() => decision.mutate({ action: 'accept', value: editing ? value : undefined })}>
          {editing ? '保存修改' : '保存为记忆'}
        </Button>
        <Button size="sm" variant="outline" disabled={decision.isPending} onClick={() => setEditing(!editing)}>
          {editing ? '取消编辑' : '编辑后保存'}
        </Button>
        <Button size="sm" variant="ghost" disabled={decision.isPending} onClick={() => decision.mutate({ action: 'reject' })}>
          不保存
        </Button>
      </div>
    </article>
  )
}
