import {
  Brain,
  ChevronDown,
  Globe2,
  ListTodo,
  Loader2,
  Search,
  Wrench,
} from 'lucide-react'
import { useId, useState } from 'react'

import type { AgentTraceItem, AgentTraceStatus } from '@/api/types'
import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'

import { toolLabel, toolStatusLabel, traceView, streamStatusLabel } from './agent-progress'
import type { Turn } from './format'

type Props = {
  turn: Turn
}

/**
 * 思考过程时间线：live 与历史共用。
 *
 * 流式默认展开；完成后默认收起；用户手动点过之后尊重选择，不再自动切换。
 */
export function AgentTracePanel({ turn }: Props) {
  const view = traceView(turn)
  // 不用 effect 同步展开状态：直接由 streaming 派生，用户操作作为覆盖值。
  const [override, setOverride] = useState<'open' | 'closed' | null>(null)
  const bodyId = useId()
  if (!view) {
    return null
  }
  const streaming = turn.phase === 'streaming'
  const expanded = override === null ? streaming : override === 'open'
  const waiting = turn.done?.awaiting_approval === true
  const summary = [
    view.rounds > 0 ? `思考 ${view.rounds} 轮` : '',
    view.toolCalls > 0 ? `调用 ${view.toolCalls} 次工具` : '',
    `耗时 ${formatElapsed(view.elapsedMS)}`,
  ].filter(Boolean).join(' · ')

  return (
    <section aria-label="思考过程" className="rounded-lg border border-border bg-surface/60">
      <button
        type="button"
        aria-expanded={expanded}
        aria-controls={bodyId}
        onClick={() => setOverride(expanded ? 'closed' : 'open')}
        className="flex w-full flex-wrap items-center gap-x-2 gap-y-1 rounded-lg px-3 py-2 text-left text-xs text-secondary transition-colors hover:bg-surface-hover"
      >
        {streaming ? (
          <Loader2 className="size-3.5 animate-spin text-accent" aria-hidden="true" />
        ) : (
          <Brain className="size-3.5 text-tertiary" aria-hidden="true" />
        )}
        <span className="font-medium">{summary}</span>
        {waiting ? <Badge variant="warning">等待确认</Badge> : null}
        <ChevronDown
          className={cn('ml-auto size-3.5 text-tertiary transition-transform', expanded && 'rotate-180')}
          aria-hidden="true"
        />
      </button>
      {expanded ? (
        <ol id={bodyId} className="space-y-3 border-t border-border px-3 py-2.5">
          {view.items.map((item, index) => (
            <TraceEntry key={traceKey(item, index)} item={item} />
          ))}
        </ol>
      ) : null}
    </section>
  )
}

function traceKey(item: AgentTraceItem, index: number): string {
  if (item.kind === 'tool' && item.call_id) {
    return `tool:${item.call_id}`
  }
  return `thinking:${item.iteration ?? 0}:${index}`
}

function TraceEntry({ item }: { item: AgentTraceItem }) {
  if (item.kind === 'thinking') {
    return (
      <li className="flex gap-2">
        <Brain className="mt-0.5 size-3.5 shrink-0 text-tertiary" aria-hidden="true" />
        <p className="min-w-0 flex-1 text-xs leading-relaxed break-words whitespace-pre-wrap text-secondary">
          {item.text}
        </p>
      </li>
    )
  }
  const status = toolStatusLabel(item.status)
  return (
    <li className="flex gap-2">
      <ToolIcon tool={item.tool ?? ''} />
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-xs font-medium text-primary">{toolLabel(item.tool ?? '')}</span>
          {status ? <Badge variant={statusVariant(item.status)}>{status}</Badge> : null}
          {item.duration_ms ? (
            <span className="text-[11px] text-tertiary">{formatDuration(item.duration_ms)}</span>
          ) : null}
        </div>
        {item.arguments ? (
          <code className="block truncate rounded bg-surface-hover px-1.5 py-0.5 font-mono text-[11px] text-tertiary">
            {item.arguments}
          </code>
        ) : null}
        {item.summary ? (
          <p className="text-xs leading-relaxed break-words text-secondary">{item.summary}</p>
        ) : null}
        {item.detail ? (
          <p className="text-[11px] leading-relaxed break-words whitespace-pre-wrap text-tertiary">{item.detail}</p>
        ) : null}
      </div>
    </li>
  )
}

function statusVariant(status?: AgentTraceStatus) {
  switch (status) {
    case 'ok':
      return 'success' as const
    case 'running':
      return 'info' as const
    case 'failed':
    case 'invalid':
    case 'unavailable':
      return 'danger' as const
    case 'rejected':
    case 'paused':
      return 'warning' as const
    default:
      return 'outline' as const
  }
}

function ToolIcon({ tool }: { tool: string }) {
  const className = 'mt-0.5 size-3.5 shrink-0 text-tertiary'
  if (tool === 'search_knowledge' || tool === 'query_knowledge') {
    return <Search className={className} aria-hidden="true" />
  }
  if (tool === 'search_memory') {
    return <Brain className={className} aria-hidden="true" />
  }
  if (tool === 'list_todos') {
    return <ListTodo className={className} aria-hidden="true" />
  }
  if (tool.startsWith('mcp_')) {
    return <Globe2 className={className} aria-hidden="true" />
  }
  return <Wrench className={className} aria-hidden="true" />
}

function formatElapsed(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return '0.0s'
  const seconds = ms / 1000
  if (seconds < 60) return `${seconds.toFixed(1)}s`
  const minutes = Math.floor(seconds / 60)
  const rest = Math.round(seconds % 60)
  return `${minutes}m ${String(rest).padStart(2, '0')}s`
}

function formatDuration(ms: number): string {
  if (ms < 1000) return `${Math.round(ms)}ms`
  return formatElapsed(ms)
}

/** 流式过程中的轻量状态行；时间线出现后仍提示当前动作。 */
export function StreamStatus({ turn }: Props) {
  const label = streamStatusLabel(turn)
  if (!label) return null
  return (
    <p role="status" className="flex items-center gap-1.5 text-xs text-tertiary">
      <Loader2 className="size-3 animate-spin text-accent" aria-hidden="true" />
      {label}
    </p>
  )
}
