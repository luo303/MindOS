import { AlertTriangle, StopCircle } from 'lucide-react'
import type { ReactNode } from 'react'
import { Link } from 'react-router'

import type { AskCitationItem, AskRetrievalItem } from '@/api/types'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'

import { toolLabel } from './agent-progress'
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
      <h2 className="bg-muted ml-auto w-fit max-w-[85%] rounded-2xl px-4 py-2.5 text-sm leading-relaxed break-words whitespace-pre-wrap">
        {turn.question}
      </h2>
      {children}
      <div className="space-y-3 break-words">
        <AgentProgress turn={turn} />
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
          {turn.done && turn.phase !== 'failed' ? (
            <p className="text-muted-foreground text-xs">
              <span>运行信息</span>
              {' · '}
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

function AgentProgress({ turn }: { turn: Turn }) {
  const steps = turn.toolSteps ?? []
  const streaming = turn.phase === 'streaming'
  const waiting = turn.done?.awaiting_approval === true
  const active = streaming ? steps.find((step) => step.state === 'running') : undefined
  const label = waiting ? '等待你确认' : !streaming ? '' : active ? `正在${toolLabel(active.tool)}`
    : turn.writing ? '正在输出回答' : steps.length > 0 ? '继续处理' : '准备回答'

  if (steps.length === 0) {
    return label ? <p role="status" className="text-muted-foreground text-xs">{label}</p> : null
  }
  return (
    <details className="text-muted-foreground rounded-md border px-3 py-2 text-xs">
      <summary className="cursor-pointer"><span role="status">{label || '本轮执行步骤'}</span></summary>
      <ol className="mt-2 list-inside list-decimal space-y-1">
        {steps.map((step, position) => (
          <li key={`${step.callId}:${position}`}>
            {toolLabel(step.tool)} · {step.state === 'ended' ? '已结束'
              : waiting ? '等待确认' : step.state === 'paused' ? '已暂停' : streaming ? '进行中' : '未完成'}
          </li>
        ))}
      </ol>
    </details>
  )
}

function AnswerBody({ turn }: { turn: Turn }) {
  // 把逐字更新限制在回答正文，避免每个字都重渲染整张 TurnCard。
  const answer = useTypewriter(turn.answer, turn.phase === 'streaming')
  // 首字之前显示骨架：空白区域会让人以为"没点上"，而这段时间可能要几秒。
  if (turn.phase === 'streaming' && turn.answer === '') {
    return (
      <div className="space-y-2" aria-busy="true" aria-label="正在生成回答">
        <Skeleton className="h-4 w-4/5" />
        <Skeleton className="h-4 w-3/5" />
      </div>
    )
  }

  if (turn.phase === 'failed') {
    return (
      <div role="alert" className="border-destructive/30 bg-destructive/5 space-y-1 rounded-md border p-3">
        <p className="text-destructive flex items-center gap-1.5 text-sm font-medium">
          <AlertTriangle className="size-4" aria-hidden="true" />
          没有拿到回答
        </p>
        <p className="text-muted-foreground text-xs break-words">{turn.error?.message}</p>
        {answer ? <p className="text-sm whitespace-pre-wrap">{answer}</p> : null}
      </div>
    )
  }

  if (turn.phase === 'refused' || turn.phase === 'withdrawn') {
    // 拒答与撤回共用灰底样式：对用户都是"没答上来"，区别只在文案。
    return (
      <div className="bg-muted/50 rounded-md border p-3">
        <p className="text-sm whitespace-pre-wrap">{answer}</p>
        {turn.reason ? (
          <p className="text-muted-foreground mt-1 text-xs">原因：{reasonLabel(turn.reason)}</p>
        ) : null}
      </div>
    )
  }

  return <MarkdownAnswer text={answer} citations={turn.citations} />
}

function CitationList({ items }: { items: AskCitationItem[] }) {
  return (
    <div className="space-y-1.5 pt-1">
      <p className="text-muted-foreground text-xs">引用来源</p>
      <ul className="grid gap-1.5 sm:grid-cols-2">
        {items.map((item) => (
          <li key={item.chunk_id}>
            <Link
              to={knowledgeHref(item.document_id, item.seq)}
              className="hover:bg-muted/60 flex items-start gap-2 rounded-md border p-2 no-underline transition-colors"
            >
              <span className="text-primary text-xs font-medium">[{item.n}]</span>
              <span className="min-w-0 space-y-0.5">
                <span className="block truncate text-xs font-medium">{item.title}</span>
                <span className="text-muted-foreground block text-xs">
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
    <details className="group border-t pt-3">
      <summary className="text-muted-foreground cursor-pointer text-xs select-none">
        本次依据（{items.length} 条）
      </summary>
      <ul className="mt-2 space-y-2">
        {items.map((item) => (
          <li key={item.chunk_id} className="bg-muted/30 rounded-md border p-2">
            <div className="flex flex-wrap items-center gap-1.5">
              <Badge variant="outline">[{item.n}]</Badge>
              <span className="truncate text-xs font-medium">{item.title}</span>
              <span className="text-muted-foreground text-xs">
                {sectionLabel(item.seq)} · {similarityLabel(item.similarity)}
              </span>
            </div>
            <p className="text-muted-foreground mt-1 line-clamp-2 text-xs break-words">{item.snippet}</p>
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
