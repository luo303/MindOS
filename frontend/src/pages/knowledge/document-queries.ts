import { useQuery } from '@tanstack/react-query'

import { documentKeys, fetchChunks, fetchDocument, fetchDocuments } from '@/api/documents'
import type { DocumentQuery, DocumentView } from '@/api/types'

import { isEmbedInFlight, isInFlight, POLL_INTERVAL_MS } from './format'

function isDocumentProcessing(doc: DocumentView): boolean {
  return isInFlight(doc.status) || isEmbedInFlight(doc.embedding.status)
}

export function useDocumentList(query: DocumentQuery) {
  return useQuery({
    queryKey: documentKeys.list(query),
    queryFn: ({ signal }) => fetchDocuments(query, signal),
    refetchInterval: ({ state }) => state.data?.items.some(isDocumentProcessing) ? POLL_INTERVAL_MS : false,
  })
}

export function useDocumentContent(activeId: number | null) {
  const id = activeId ?? 0
  const detailQuery = useQuery({
    queryKey: documentKeys.detail(id),
    queryFn: ({ signal }) => fetchDocument(id, signal),
    enabled: activeId !== null,
    refetchInterval: ({ state }) =>
      state.data && isDocumentProcessing(state.data) ? POLL_INTERVAL_MS : false,
  })
  const chunksQuery = useQuery({
    queryKey: documentKeys.chunks(id),
    queryFn: ({ signal }) => fetchChunks(id, signal),
    enabled: activeId !== null,
    refetchInterval: ({ state }) => {
      const doc = detailQuery.data
      if (!doc) return false

      // 解析结束后继续轮询，直到分块总数与文档详情一致。
      const loaded = state.data?.total ?? 0
      return isInFlight(doc.status) || loaded !== doc.chunk_count ? POLL_INTERVAL_MS : false
    },
  })
  return { detailQuery, chunksQuery }
}
