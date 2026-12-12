import { ChevronLeft, ChevronRight } from 'lucide-react'

import type { DocumentView } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'

import { formatDate, PAGE_SIZE, sourceLabel, statusMeta } from './format'

export function DocumentList({
  items,
  total,
  page,
  activeId,
  onSelect,
  onPageChange,
}: {
  items: DocumentView[]
  total: number
  page: number
  activeId: number | null
  onSelect: (id: number) => void
  onPageChange: (page: number) => void
}) {
  const pageCount = Math.max(1, Math.ceil(total / PAGE_SIZE))

  return (
    <div className="space-y-2">
      <ul className="space-y-px">
        {items.map((doc) => (
          <li key={doc.id}>
            <button
              type="button"
              onClick={() => onSelect(doc.id)}
              aria-current={doc.id === activeId ? 'true' : undefined}
              className={
                'flex w-full flex-col gap-1 rounded-md px-2.5 py-2 text-left transition-colors ' +
                (doc.id === activeId
                  ? 'bg-surface-active text-primary'
                  : 'text-secondary hover:bg-surface-hover hover:text-primary')
              }
            >
              <span className="flex w-full items-center gap-2">
                <span
                  className={
                    'size-1.5 shrink-0 rounded-full ' +
                    (doc.status === 'ready'
                      ? 'bg-success'
                      : doc.status === 'failed'
                        ? 'bg-danger'
                        : 'bg-warning')
                  }
                  aria-hidden="true"
                />
                <span className="block min-w-0 flex-1 truncate text-[13px] font-medium">{doc.title}</span>
              </span>
              <span className="flex flex-wrap items-center gap-x-2 pl-3.5 text-[11px] text-tertiary">
                <span>{sourceLabel[doc.source_type]}</span>
                <span aria-hidden="true">·</span>
                <span>{doc.status === 'ready' ? formatDate(doc.created_at) : statusMeta[doc.status].label}</span>
                {doc.chunk_count > 0 ? (
                  <>
                    <span aria-hidden="true">·</span>
                    <span>{doc.chunk_count} 块</span>
                  </>
                ) : null}
              </span>
            </button>
          </li>
        ))}
      </ul>

      {total > PAGE_SIZE ? (
        <div className="flex items-center justify-between gap-1 border-t border-border pt-2">
          <Button variant="ghost" size="icon" disabled={page <= 1} onClick={() => onPageChange(page - 1)} aria-label="上一页">
            <ChevronLeft aria-hidden="true" />
          </Button>
          <p className="text-[11px] text-tertiary">
            {page} / {pageCount} · 共 {total} 条
          </p>
          <Button variant="ghost" size="icon" disabled={page >= pageCount} onClick={() => onPageChange(page + 1)} aria-label="下一页">
            <ChevronRight aria-hidden="true" />
          </Button>
        </div>
      ) : null}
    </div>
  )
}

export function DocumentSkeleton() {
  return (
    <div aria-busy="true" className="space-y-2">
      <Skeleton className="h-10 w-full" />
      <Skeleton className="h-10 w-full" />
      <Skeleton className="h-10 w-5/6" />
    </div>
  )
}
