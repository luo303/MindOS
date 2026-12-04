import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'

import {
  backfillEmbeddings,
  cancelProcessing,
  createNote,
  documentKeys,
  embedDocument,
  reindexDocument,
  uploadDocument,
} from '@/api/documents'

import { fetchSettings, queryKeys } from '@/api/system'
import { describeError } from '@/api/errors'
import type { DocumentFilters, DocumentList as DocumentListData, DocumentQuery, ImportedDocumentView } from '@/api/types'
import { ErrorState } from '@/components/error-state'
import { Alert } from '@/components/ui/alert'
import { Drawer } from '@/components/ui/drawer'
import { Modal } from '@/components/ui/modal'
import { useToast } from '@/lib/toast'

import { DocumentDetail } from '@/pages/knowledge/document-detail'
import { DocumentSkeleton } from '@/pages/knowledge/document-list'
import { useDocumentContent, useDocumentList } from '@/pages/knowledge/document-queries'
import { DocumentSidebar } from '@/pages/knowledge/document-sidebar'
import { DocumentFilterDialog } from '@/pages/knowledge/filter-bar'
import { emptyFilters, PAGE_SIZE } from '@/pages/knowledge/format'
import { NoteComposer, type NoteDraft } from '@/pages/knowledge/note-composer'
import { UploadComposer, type UploadDraft } from '@/pages/knowledge/upload-composer'

export function KnowledgePage() {
  const queryClient = useQueryClient()
  const notify = useToast()
  // 引用深链里的 chunk 是从 0 开始的分块序号。
  const [searchParams] = useSearchParams()
  const deepLinkDoc = Number(searchParams.get('doc'))
  const hasDeepLink = Number.isFinite(deepLinkDoc) && deepLinkDoc > 0
  const chunkParam = searchParams.get('chunk')
  const deepLinkChunk = chunkParam === null ? null : Number(chunkParam)

  const [page, setPage] = useState(1)
  const [filters, setFilters] = useState<DocumentFilters>(emptyFilters)
  const [selectedId, setSelectedId] = useState<number | null>(hasDeepLink ? deepLinkDoc : null)
  const [composerOpen, setComposerOpen] = useState(false)
  const [uploadOpen, setUploadOpen] = useState(false)
  const [pendingFile, setPendingFile] = useState<File | null>(null)
  const [filterOpen, setFilterOpen] = useState(false)

  // 每个深链只处理一次，随后由列表选择决定当前文档。
  const lastDeepLinkRef = useRef<number | null>(null)
  useEffect(() => {
    if (!hasDeepLink || lastDeepLinkRef.current === deepLinkDoc) {
      return
    }
    lastDeepLinkRef.current = deepLinkDoc
    setSelectedId(deepLinkDoc)
  }, [hasDeepLink, deepLinkDoc])

  const offset = (page - 1) * PAGE_SIZE
  const query: DocumentQuery = { limit: PAGE_SIZE, offset, ...filters }
  const listQuery = useDocumentList(query)
  const activeId = selectedId ?? listQuery.data?.items[0]?.id ?? null
  const { detailQuery, chunksQuery } = useDocumentContent(activeId)

  const settingsQuery = useQuery({
    queryKey: queryKeys.settings,
    queryFn: ({ signal }) => fetchSettings(signal),
    staleTime: 60_000,
  })
  // 旧版 /settings 没有 embedding 字段。
  const embeddingConfigured = settingsQuery.data?.embedding?.api_key_configured ?? false

  const invalidateDocuments = () => {
    void queryClient.invalidateQueries({ queryKey: documentKeys.all })
  }

  const afterImport = (doc: ImportedDocumentView) => {
    setSelectedId(doc.id)
    setPage(1)
    setComposerOpen(false)
    setUploadOpen(false)
    setPendingFile(null)
    notify(doc.existed
      ? `内容与已有文档一致，已复用《${doc.title}》，没有重复入库。`
      : `已受理《${doc.title}》，正在后台解析。`, 'info')
    invalidateDocuments()
  }

  const uploadMutation = useMutation({
    mutationFn: (draft: UploadDraft & { file: File }) =>
      uploadDocument(draft.file, { collection: draft.collection, tags: draft.tags }),
    onSuccess: afterImport,
  })
  const noteMutation = useMutation({
    mutationFn: (draft: NoteDraft) =>
      createNote({ content: draft.content, title: draft.title, collection: draft.collection, tags: draft.tags }),
    onSuccess: afterImport,
  })
  const afterDelete = (id: number) => {
    queryClient.setQueryData<DocumentListData>(documentKeys.list(query), (current) => {
      if (!current?.items.some((doc) => doc.id === id)) {
        return current
      }
      return { ...current, items: current.items.filter((doc) => doc.id !== id), total: current.total - 1 }
    })
    setSelectedId((current) => (current === id ? null : current))
    invalidateDocuments()
  }
  const reindexMutation = useMutation({
    mutationFn: () => reindexDocument(activeId as number),
    onSuccess: () => {
      notify('已提交重新处理请求', 'info')
      invalidateDocuments()
    },
    onError: (error) => notify(`重新处理失败：${describeError(error)}`, 'error'),
  })
  const cancelMutation = useMutation({
    mutationFn: () => cancelProcessing(activeId as number),
    onSuccess: () => {
      notify('已提交取消请求', 'info')
      invalidateDocuments()
    },
    onError: (error) => notify(`取消处理失败：${describeError(error)}`, 'error'),
  })
  const embedMutation = useMutation({
    mutationFn: () => embedDocument(activeId as number),
    onSuccess: () => {
      notify('已提交向量重建请求', 'info')
      invalidateDocuments()
    },
    onError: (error) => notify(`提交向量重建失败：${describeError(error)}`, 'error'),
  })
  const backfillMutation = useMutation({
    mutationFn: () => backfillEmbeddings(),
    onSuccess: (res) => {
      notify(
        `已排队 ${res.enqueued} 篇，跳过 ${res.skipped} 篇（已在排队）` +
          (res.remaining > 0 ? `，还剩 ${res.remaining} 篇待补齐，可再点一次。` : '，没有剩余待补齐的文档。'),
        'info',
      )
      invalidateDocuments()
    },
    onError: (error) => notify(`补齐向量失败：${describeError(error)}`, 'error'),
  })

  const startUpload = () => {
    uploadMutation.reset()
    setUploadOpen(true)
    setComposerOpen(false)
  }

  const closeUpload = () => {
    setUploadOpen(false)
    setPendingFile(null)
  }

  const changeFilters = (next: DocumentFilters) => {
    setFilters(next)
    setPage(1)
    setSelectedId(null)
    setFilterOpen(false)
  }

  const filterCount = [filters.collection, filters.tag, filters.status].filter(Boolean).length

  return (
    <div className="flex h-full min-h-0 flex-col md:flex-row">
      <DocumentSidebar
        listQuery={listQuery}
        page={page}
        activeId={activeId}
        filterCount={filterCount}
        composerOpen={composerOpen}
        uploading={uploadMutation.isPending}
        embeddingConfigured={embeddingConfigured}
        backfilling={backfillMutation.isPending}
        onSelect={setSelectedId}
        onPageChange={setPage}
        onOpenNote={() => {
          noteMutation.reset()
          setComposerOpen(true)
          setUploadOpen(false)
        }}
        onOpenUpload={startUpload}
        onBackfill={() => backfillMutation.mutate()}
        onOpenFilters={() => setFilterOpen(true)}
      />

      <main className="relative min-w-0 flex-1 overflow-hidden">
        <div className="h-full overflow-y-auto">
          <div className="mx-auto max-w-4xl p-4 sm:p-6">
            {activeId !== null ? (
              <section aria-label="文档详情">
                {detailQuery.isPending ? (
                  <DocumentSkeleton />
                ) : detailQuery.error ? (
                  <ErrorState
                    title="读取文档详情失败"
                    description={describeError(detailQuery.error)}
                    onRetry={() => void detailQuery.refetch()}
                    retrying={detailQuery.isFetching}
                  />
                ) : (
                  <DocumentDetail
                    key={detailQuery.data.id}
                    doc={detailQuery.data}
                    chunks={chunksQuery.data?.items ?? []}
                    chunkTotal={chunksQuery.data?.total ?? 0}
                    chunksLoading={chunksQuery.isPending}
                    highlightSeq={activeId === deepLinkDoc ? deepLinkChunk : null}
                    reindexing={reindexMutation.isPending}
                    embedding={embedMutation.isPending}
                    cancelling={cancelMutation.isPending}
                    onReindex={() => reindexMutation.mutate()}
                    onEmbed={() => embedMutation.mutate()}
                    onCancelProcessing={() => cancelMutation.mutate()}
                    onDeleted={afterDelete}
                  />
                )}
              </section>
            ) : null}
          </div>
        </div>
      </main>

      <Modal
        open={uploadOpen}
        title="导入文件"
        onClose={closeUpload}
      >
        {uploadMutation.error ? <Alert title="文件导入失败" className="mb-3">{describeError(uploadMutation.error)}</Alert> : null}
        <UploadComposer
          file={pendingFile}
          saving={uploadMutation.isPending}
          onSelectFile={setPendingFile}
          onCancel={closeUpload}
          onSubmit={(draft) => {
            if (pendingFile) {
              uploadMutation.mutate({ ...draft, file: pendingFile })
            }
          }}
        />
      </Modal>

      <Drawer open={composerOpen} title="新建笔记" onClose={() => setComposerOpen(false)}>
        {noteMutation.error ? <Alert title="笔记保存失败" className="mb-3">{describeError(noteMutation.error)}</Alert> : null}
        <NoteComposer
          saving={noteMutation.isPending}
          onCancel={() => setComposerOpen(false)}
          onSubmit={(draft) => noteMutation.mutate(draft)}
        />
      </Drawer>

      {filterOpen ? (
        <DocumentFilterDialog filters={filters} onChange={changeFilters} onClose={() => setFilterOpen(false)} />
      ) : null}
    </div>
  )
}
