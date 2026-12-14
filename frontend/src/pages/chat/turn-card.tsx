import { AlertTriangle, CircleSlash, Sparkles, StopCircle } from 'lucide-react'
import type { ReactNode } from 'react'
import { Link } from 'react-router'

import type { AskCitationItem, AskRetrievalItem } from '@/api/types'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

import { traceView } from './agent-progress'
import { AgentTracePanel } from './agent-trace'
import {
  knowledgeHref,
  sectionLabel,
  similarityLabel,
  type Turn,
} from './format'
import { MarkdownAnswer } from './markdown-answer'
import { useTypewriter } from './use-typewriter'

type Props = {
  turn: Turn
  onStop: () => void
  children?: ReactNode
}

export function TurnCard({ turn, onStop, children }: Props) {
  const streaming = turn.phase === 'streaming'

  return (
    <article id={turn.messageId ? `chat-message-${turn.messageId}` : undefined} className="space-y-3">
      {/* 用户问题 */}
      <div className="flex justify-end">
        <h2 className="max-w-[85%] rounded-lg border border-border bg-surface px-3.5 py-2 text-sm leading-relaxed break-words whitespace-pre-wrap text-primary">
          {turn.question}
        </h2>
      </div>
      {children}
      <div className="space-y-3 break-words">
        <AgentTracePanel turn={turn} />
        <AnswerBody turn={turn} />

        {turn.citations.length > 0 ? <CitationList items={turn.citations} /> : null}
        {turn.hits.length > 0 ? <RetrievalPanel items={turn.hits} /> : null}

        <div className="flex flex-wrap items-center gap-2">
          {streaming ? (
            <Button variant="outline" size="sm" onClick={onStop}>
              <StopCircle aria-hidden="true" />
              停止
            </Button>
          ) : null}
          <VerdictBadge turn={turn} />
          {turn.done && turn.phase !== 'failed' ? (
            <p className="text-[11px] text-tertiary">
              {(turn.done.latency_ms / 1000).toFixed(1)}s · 输入 {turn.done.prompt_tokens} / 输出{' '}
              {turn.done.completion_tokens} tokens
              {turn.done.run_id > 0 ? ` · #${turn.done.run_id}` : ''}
            </p>
          ) : null}
        </div>
      </div>
    </article>
  )
}

/** 回答质量徽章：MindOS 的差异化信息——这条回答是否可信、依据如何。 */
function VerdictBadge({ turn }: { turn: Turn }) {
  if (turn.phase === 'streaming') return null
  if (turn.phase === 'refused' || turn.phase === 'withdrawn') {
    return (
      <Badge variant="warning">
        <CircleSlash className="size-3" aria-hidden="true" />
        依据不足
      </Badge>
    )
  }
  if (turn.phase === 'failed') {
    return <Badge variant="danger">未完成</Badge>
  }
  if (turn.citations.length > 0) {
    return <Badge variant="success">已回答 · {turn.citations.length} 处引用</Badge>
  }
  return <Badge variant="default">已回答</Badge>
}

function AnswerBody({ turn }: { turn: Turn }) {
  // 把逐字更新限制在回答正文，避免每个字都重渲染整张 TurnCard。
  const streaming = turn.phase === 'streaming'
  const hasAnswer = turn.answer.trim() !== ''
  const answer = useTypewriter(turn.answer, streaming && hasAnswer)
  if (streaming && !hasAnswer) {
    // 已有思考或工具步骤时，时间线就是进度提示，不再占用正文区域。
    return traceView(turn) ? null : <WaitingForResponse />
  }

  if (turn.phase === 'failed') {
    return (
      <div role="alert" className="space-y-1 rounded-lg border border-danger/30 bg-danger/5 p-3">
        <p className="flex items-center gap-1.5 text-sm font-medium text-danger">
          <AlertTriangle className="size-4" aria-hidden="true" />
          没有拿到回答
        </p>
        <p className="text-xs break-words text-secondary">{turn.error?.message}</p>
        {answer ? <p className="text-sm whitespace-pre-wrap text-primary">{answer}</p> : null}
      </div>
    )
  }

  if (turn.phase === 'refused' || turn.phase === 'withdrawn') {
    // 拒答与撤回共用低对比样式：对用户都是"没答上来"，区别只在文案。
    return (
      <div className="rounded-lg border border-border bg-surface p-3">
        <p className="text-sm whitespace-pre-wrap text-primary">{answer}</p>
        {turn.reason ? (
          <p className="mt-1 text-xs text-tertiary">原因：{reasonLabel(turn.reason)}</p>
        ) : null}
      </div>
    )
  }

  return <MarkdownAnswer text={answer} citations={turn.citations} />
}

function WaitingForResponse() {
  return (
    <div role="status" className="inline-flex max-w-full items-center gap-2.5 rounded-lg border border-border bg-surface py-1.5 ps-1.5 pe-3 text-xs text-secondary">
      <span className="grid size-7 shrink-0 place-items-center rounded-md bg-accent-subtle text-accent" aria-hidden="true">
        <Sparkles className="size-3.5" />
      </span>
      <span className="font-medium">等待 Lore 响应</span>
      <span className="flex shrink-0 gap-1 text-accent" aria-hidden="true">
        <span className="size-1 rounded-full bg-current motion-safe:animate-pulse" />
        <span className="size-1 rounded-full bg-current motion-safe:animate-pulse [animation-delay:180ms]" />
        <span className="size-1 rounded-full bg-current motion-safe:animate-pulse [animation-delay:360ms]" />
      </span>
    </div>
  )
}

function CitationList({ items }: { items: AskCitationItem[] }) {
  return (
    <div className="space-y-1.5 pt-1">
      <p className="text-[11px] font-medium uppercase tracking-wide text-tertiary">引用来源</p>
      <ul className="grid gap-1.5 sm:grid-cols-2">
        {items.map((item) => (
          <li key={item.chunk_id}>
            <Link
              to={knowledgeHref(item.document_id, item.seq)}
              className="flex items-start gap-2 rounded-md border border-border bg-surface p-2 no-underline transition-colors hover:border-border-hover"
            >
              <span className="text-xs font-medium text-accent">[{item.n}]</span>
              <span className="min-w-0 space-y-0.5">
                <span className="block truncate text-xs font-medium text-primary">{item.title}</span>
                <span className="block text-[11px] text-tertiary">
                  {sectionLabel(item.seq)} · {similarityLabel(item.similarity)}
                </span>
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </div>
  )
}

function RetrievalPanel({ items }: { items: AskRetrievalItem[] }) {
  return (
    <details className="group border-t border-border pt-3">
      <summary className="cursor-pointer select-none text-[11px] text-tertiary">
        本次依据（{items.length} 条）
      </summary>
      <ul className="mt-2 space-y-2">
        {items.map((item) => (
          <li key={item.chunk_id} className="rounded-md border border-border bg-surface p-2">
            <div className="flex flex-wrap items-center gap-1.5">
              <Badge variant="outline">[{item.n}]</Badge>
              <span className="truncate text-xs font-medium text-primary">{item.title}</span>
              <span className="text-[11px] text-tertiary">
                {sectionLabel(item.seq)} · {similarityLabel(item.similarity)}
              </span>
            </div>
            <p className="mt-1 line-clamp-2 text-xs break-words text-secondary">{item.snippet}</p>
          </li>
        ))}
      </ul>
    </details>
  )
}

/**
 * 裁决原因的人类可读版。
 *
 * 不直接把后端的 reason 文案显示出来：那些是给机器看的稳定标识，
 * 直接把 no_evidence 展示给用户等于让他去读代码。
 */
function reasonLabel(reason: string): string {
  switch (reason) {
    case 'no_evidence':
      return '检索到的内容与问题无关'
    case 'no_citation':
      return '回答没有标注来源'
    case 'unknown_citation':
      return '回答引用了不存在的来源'
    case 'model_refused':
      return '模型判断资料不足'
    default:
      return reason
  }
}
