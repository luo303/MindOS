import type { UseQueryResult } from '@tanstack/react-query'
import { Loader2, NotebookPen, SlidersHorizontal, Sparkles, Upload } from 'lucide-react'

import { describeError } from '@/api/errors'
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
    <aside className="bg-muted/20 flex max-h-[45%] w-full shrink-0 flex-col border-b md:max-h-none md:w-72 md:border-r md:border-b-0">
      <div className="space-y-2 border-b p-3">
        <div className="flex items-baseline justify-between">
          <h1 className="text-lg font-semibold tracking-tight">知识库</h1>
          <span className="text-muted-foreground text-xs tabular-nums">{total}</span>
        </div>

        <div className="flex flex-col gap-2">
          <Button
            variant="spotlight"
            size="sm"
            onClick={onOpenNote}
            aria-expanded={composerOpen}
          >
            <NotebookPen aria-hidden="true" />
            写笔记
          </Button>
          <Button
            variant="spotlight"
            size="sm"
            onClick={onOpenUpload}
            disabled={uploading}
          >
            {uploading ? (
              <Loader2 className="animate-spin" aria-hidden="true" />
            ) : (
              <Upload aria-hidden="true" />
            )}
            {uploading ? '导入中' : '上传文件'}
          </Button>
          {embeddingConfigured ? (
            <Button
              variant="spotlight"
              size="sm"
              onClick={onBackfill}
              disabled={backfilling}
            >
              {backfilling ? (
                <Loader2 className="animate-spin" aria-hidden="true" />
              ) : (
                <Sparkles aria-hidden="true" />
              )}
              补齐向量
            </Button>
          ) : null}
          <Button
            variant="spotlight"
            size="sm"
            onClick={onOpenFilters}
          >
            <SlidersHorizontal aria-hidden="true" />
            筛选
            {filterCount > 0 ? (
              <span className="bg-primary text-primary-foreground ml-auto rounded-full px-1.5 text-[10px] tabular-nums">
                {filterCount}
              </span>
            ) : null}
          </Button>
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto p-2">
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
            <EmptyState title={filterCount > 0 ? '没有符合条件的文档' : '还没有文档'} />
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
    </aside>
  )
}
