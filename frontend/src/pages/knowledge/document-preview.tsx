import { useEffect } from 'react'

import type { ChunkView } from '@/api/types'
import { Markdown } from '@/components/markdown'
import { Skeleton } from '@/components/ui/skeleton'

export function DocumentPreview({
  chunks,
  total,
  highlightSeq,
  markdown,
  loading,
}: {
  chunks: ChunkView[]
  total: number
  highlightSeq: number | null
  markdown: boolean
  loading: boolean
}) {
  // 深链可能先于分块加载，等目标元素渲染后再滚动。
  useEffect(() => {
    if (highlightSeq === null) return

    const target = document.getElementById(`chunk-${highlightSeq}`)
    target?.scrollIntoView({ block: 'center', behavior: 'smooth' })
  }, [highlightSeq, chunks.length])

  if (loading) {
    return (
      <div aria-busy="true" className="space-y-3">
        <Skeleton className="h-4 w-32" />
        <Skeleton className="h-24 w-full" />
      </div>
    )
  }

  return (
    <section className="space-y-3 border-t pt-4" aria-labelledby="chunks-heading">
      <h3 id="chunks-heading" className="text-sm font-semibold">分块预览</h3>

      {total === 0 ? <p className="text-muted-foreground text-sm">暂无分块</p> : null}

      {chunks.map((chunk) => (
        <article
          key={chunk.id}
          id={`chunk-${chunk.seq}`}
          className={highlightSeq === chunk.seq ? 'bg-accent/50 ring-primary/40 rounded-md p-3 ring-2' : 'rounded-md p-3'}
        >
          <header className="mb-2 space-y-1">
            <h4 className="text-sm font-medium break-words">
              <span className="text-muted-foreground mr-2 font-mono">#{chunk.seq}</span>
              {chunk.heading}
            </h4>
            <p className="text-muted-foreground font-mono text-xs" title="偏移以 Unicode 码点计">
              [{chunk.start_offset}, {chunk.end_offset}) · 约 {chunk.token_count} tokens
            </p>
          </header>
          {markdown ? (
            <Markdown
              text={chunk.content}
              className="text-sm leading-7 [&>*:first-child]:mt-0 [&>*:last-child]:mb-0"
            />
          ) : (
            <pre className="text-sm leading-7 wrap-anywhere whitespace-pre-wrap [font-family:inherit]">
              {chunk.content}
            </pre>
          )}
        </article>
      ))}
    </section>
  )
}
