import { useQuery } from '@tanstack/react-query'
import type { UseQueryResult } from '@tanstack/react-query'
import { Loader2, NotebookPen, SlidersHorizontal, Sparkles, Upload } from 'lucide-react'

import { describeError } from '@/api/errors'
import { fetchKnowledgeStats, statsKeys } from '@/api/stats'
import type { DocumentList as DocumentListData } from '@/api/types'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'

import { DocumentList, DocumentSkeleton } from './document-list'

type Props = {
  listQuery: UseQueryResult<DocumentListData>
  page: number
  activeId: number | null
  filterCount: number
  composerOpen: boolean
  uploading: boolean
  embeddingConfigured: boolean
  backfilling: boolean
  onSelect: (id: number) => void
  onPageChange: (page: number) => void
  onOpenNote: () => void
  onOpenUpload: () => void
  onBackfill: () => void
  onOpenFilters: () => void
}

export function DocumentSidebar({
  listQuery,
  page,
  activeId,
  filterCount,
  composerOpen,
  uploading,
  embeddingConfigured,
  backfilling,
  onSelect,
  onPageChange,
  onOpenNote,
  onOpenUpload,
  onBackfill,
  onOpenFilters,
}: Props) {
  const items = listQuery.data?.items ?? []
  const total = listQuery.data?.total ?? 0

  return (
    <aside className="flex max-h-[45%] w-full shrink-0 flex-col border-b border-border bg-surface md:max-h-none md:w-64 md:border-r md:border-b-0">
      <div className="space-y-2 border-b border-border p-2">
        <div className="flex items-baseline justify-between px-1 pt-1">
          <h1 className="text-sm font-semibold tracking-tight text-primary">知识库</h1>
          <span className="text-[11px] tabular-nums text-tertiary">{total}</span>
        </div>

        <div className="grid grid-cols-2 gap-1.5">
          <Button variant="outline" size="sm" className="justify-start" onClick={onOpenNote} aria-expanded={composerOpen}>
            <NotebookPen aria-hidden="true" />
            写笔记
          </Button>
          <Button variant="outline" size="sm" className="justify-start" aria-label="上传文件" onClick={onOpenUpload} disabled={uploading}>
            {uploading ? <Loader2 className="spinner" aria-hidden="true" /> : <Upload aria-hidden="true" />}
            {uploading ? '导入中' : '上传'}
          </Button>
          {embeddingConfigured ? (
            <Button variant="outline" size="sm" className="justify-start" onClick={onBackfill} disabled={backfilling}>
              {backfilling ? <Loader2 className="spinner" aria-hidden="true" /> : <Sparkles aria-hidden="true" />}
              补齐向量
            </Button>
          ) : null}
          <Button variant="outline" size="sm" className="justify-start" onClick={onOpenFilters}>
            <SlidersHorizontal aria-hidden="true" />
            筛选
            {filterCount > 0 ? (
              <span className="ml-auto rounded bg-accent/15 px-1.5 text-[10px] tabular-nums text-accent">
                {filterCount}
              </span>
            ) : null}
          </Button>
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
        <section aria-label="文档列表">
          {listQuery.isPending ? (
            <DocumentSkeleton />
          ) : listQuery.error ? (
            <ErrorState
              title="读取文档列表失败"
              description={describeError(listQuery.error)}
              onRetry={() => void listQuery.refetch()}
              retrying={listQuery.isFetching}
            />
          ) : items.length === 0 ? (
            <EmptyState title={filterCount > 0 ? '没有符合条件的文档' : '还没有文档'} description={filterCount > 0 ? undefined : '上传文件或写一条笔记开始。'} />
          ) : (
            <DocumentList
              items={items}
              total={total}
              page={page}
              activeId={activeId}
              onSelect={onSelect}
              onPageChange={onPageChange}
            />
          )}
        </section>
      </div>

      <KnowledgeStatsPanel />
    </aside>
  )
}

/** 知识地图：向量覆盖率、分类分布与标签，一眼看清知识库结构。 */
function KnowledgeStatsPanel() {
  const { data } = useQuery({
    queryKey: statsKeys.knowledge,
    queryFn: ({ signal }) => fetchKnowledgeStats(signal),
    staleTime: 30_000,
  })
  if (!data) return null

  const coverage = Math.round((data.embedding_coverage ?? 0) * 100)
  const maxCollection = Math.max(1, ...data.by_collection.map((item) => item.count))

  return (
    <div className="space-y-3 border-t border-border p-3">
      <div className="flex items-center justify-between">
        <span className="text-[11px] font-medium uppercase tracking-wide text-tertiary">向量覆盖</span>
        <span className="text-[11px] tabular-nums text-secondary">{coverage}%</span>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-surface-hover">
        <div className="h-full rounded-full bg-accent transition-[width] duration-500" style={{ width: `${coverage}%` }} />
      </div>

      {data.by_collection.length > 0 ? (
        <div className="space-y-1.5">
          <span className="text-[11px] font-medium uppercase tracking-wide text-tertiary">分类</span>
          {data.by_collection.slice(0, 5).map((item) => (
            <div key={item.name} className="space-y-0.5">
              <div className="flex items-center justify-between text-[11px]">
                <span className="truncate text-secondary">{item.name}</span>
                <span className="tabular-nums text-tertiary">{item.count}</span>
              </div>
              <div className="h-1 overflow-hidden rounded-full bg-surface-hover">
                <div
                  className="h-full rounded-full bg-accent/70"
                  style={{ width: `${(item.count / maxCollection) * 100}%` }}
                />
              </div>
            </div>
          ))}
        </div>
      ) : null}

      {data.by_tag.length > 0 ? (
        <div className="flex flex-wrap gap-1">
          {data.by_tag.slice(0, 8).map((tag) => (
            <span key={tag.name} className="rounded bg-surface-hover px-1.5 py-0.5 text-[10px] text-secondary">
              {tag.name} {tag.count}
            </span>
          ))}
        </div>
      ) : null}
    </div>
  )
}
