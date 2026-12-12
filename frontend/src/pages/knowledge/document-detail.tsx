import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Loader2, Pencil, RefreshCw, Sparkles, Trash2 } from 'lucide-react'
import { useState } from 'react'

import { deleteDocument, documentKeys, updateDocument } from '@/api/documents'
import { describeError } from '@/api/errors'
import type { ChunkView, DocumentPatch, DocumentView, EmbedStatus } from '@/api/types'
import { DeleteConfirmDialog } from '@/components/delete-confirm-dialog'
import { useToast } from '@/lib/toast'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { StatusPill } from '@/components/status-pill'

import { DocumentMetadataDialog } from './document-metadata-dialog'
import { DocumentPreview } from './document-preview'

import {
  embedMeta,
  formatBytes,
  formatDate,
  isEmbedInFlight,
  isInFlight,
  isMarkdownDocument,
  sourceLabel,
  statusMeta,
} from './format'

type DetailProps = {
  doc: DocumentView
  chunks: ChunkView[]
  chunkTotal: number
  chunksLoading: boolean
  reindexing: boolean
  cancelling: boolean
  embedding: boolean
  highlightSeq: number | null
  onReindex: () => void
  onEmbed: () => void
  onCancelProcessing: () => void
  onDeleted: (id: number) => void
}

export function DocumentDetail({
  doc,
  chunks,
  chunkTotal,
  chunksLoading,
  reindexing,
  cancelling,
  embedding,
  highlightSeq,
  onReindex,
  onEmbed,
  onCancelProcessing,
  onDeleted,
}: DetailProps) {
  const queryClient = useQueryClient()
  const notify = useToast()
  const [dialog, setDialog] = useState<'edit' | 'delete' | null>(null)
  const updateMutation = useMutation({
    mutationFn: (patch: DocumentPatch) => updateDocument(doc.id, patch),
    onSuccess: (updated) => {
      queryClient.setQueryData(documentKeys.detail(updated.id), updated)
      setDialog(null)
      notify('文档信息已更新')
      void queryClient.invalidateQueries({ queryKey: documentKeys.all })
    },
    onError: (error) => notify(`保存文档信息失败：${describeError(error)}`, 'error'),
  })
  const deleteMutation = useMutation({
    mutationFn: deleteDocument,
    onSuccess: (_result, id) => {
      setDialog(null)
      notify('文档已删除')
      onDeleted(id)
    },
    onError: (error) => notify(`删除文档失败：${describeError(error)}`, 'error'),
  })
  const embed = doc.embedding
  const embedLabel = embedMeta[embed.status]
  const embedBusy = embedding || isEmbedInFlight(embed.status)

  return (
    <div className="space-y-5">
      <div className="space-y-4">
        <header className="space-y-2">
          <h2 className="text-xl font-semibold tracking-tight break-words">{doc.title}</h2>
          <div className="flex flex-wrap items-center gap-2">
            <StatusPill tone={statusMeta[doc.status].tone}>{statusMeta[doc.status].label}</StatusPill>
            <StatusPill tone={embedLabel.tone}>{embedLabel.label}</StatusPill>
          </div>
          {embed.status === 'failed' && embed.error_message ? (
            <p role="alert" className="text-destructive text-xs break-words">
              向量化失败：{embed.error_message}
              {embed.error_code ? `（${embed.error_code}）` : ''}
              {embed.chunks > 0 ? ` 上次成功的 ${embed.chunks} 块向量仍可用。` : ''}
            </p>
          ) : null}
          {doc.status === 'failed' && doc.error_message ? (
            <p role="alert" className="text-destructive text-xs break-words">
              处理失败：{doc.error_message}
              {doc.error_code ? `（${doc.error_code}）` : ''}
            </p>
          ) : null}
        </header>

        <div className="space-y-3">
          <MetadataRow doc={doc} />

          <div className="flex flex-wrap items-center gap-2">
            <Button variant="secondary" size="sm" onClick={() => {
              updateMutation.reset()
              setDialog('edit')
            }}>
              <Pencil aria-hidden="true" />
              编辑分类与标签
            </Button>
            <Button variant="ghost" size="sm" onClick={onReindex} disabled={reindexing}>
              {reindexing ? <Loader2 className="animate-spin" aria-hidden="true" /> : <RefreshCw aria-hidden="true" />}
              {reindexing ? '重新切分中' : '重新切分'}
            </Button>
            <Button variant="ghost" size="sm" onClick={onEmbed} disabled={embedBusy || doc.status !== 'ready'}>
              {embedBusy ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Sparkles aria-hidden="true" />}
              {embedActionLabel(embed.status)}
            </Button>
            {isInFlight(doc.status) ? (
              <Button variant="outline" size="sm" onClick={onCancelProcessing} disabled={cancelling}>
                {cancelling ? <Loader2 className="animate-spin" aria-hidden="true" /> : null}
                {cancelling ? '取消中' : '取消处理'}
              </Button>
            ) : null}
            <Button variant="ghost" size="sm" onClick={() => {
              deleteMutation.reset()
              setDialog('delete')
            }}>
              <Trash2 aria-hidden="true" />
              删除
            </Button>
          </div>
        </div>

        <details className="text-muted-foreground text-xs">
          <summary className="w-fit cursor-pointer py-1.5">文件信息</summary>
          <div className="space-y-1.5 pt-1 break-words">
            <p>{sourceLabel[doc.source_type]} · {doc.mime} · {formatBytes(doc.size_bytes)}</p>
            <p>创建于 {formatDate(doc.created_at)}</p>
            {embed.status === 'done' ? (
              <p>
                {embed.chunks} 块已向量化 · {embed.model} · {embed.dimensions} 维
                {embed.embedded_at ? ` · ${formatDate(embed.embedded_at)}` : ''}
              </p>
            ) : null}
            <p className="font-mono break-all">sha256: {doc.content_hash}</p>
          </div>
        </details>
      </div>

      <DocumentPreview
        chunks={chunks}
        total={chunkTotal}
        highlightSeq={highlightSeq}
        markdown={isMarkdownDocument(doc)}
        loading={chunksLoading}
      />
      {dialog === 'edit' ? (
        <DocumentMetadataDialog
          doc={doc}
          saving={updateMutation.isPending}
          onCancel={() => setDialog(null)}
          onSubmit={updateMutation.mutate}
        />
      ) : null}
      {dialog === 'delete' ? (
        <DeleteConfirmDialog
          title="删除文档"
          targetName={doc.title}
          consequence={`文档、${doc.chunk_count} 个分块与原始文件会一并移除，无法恢复。`}
          pending={deleteMutation.isPending}
          onCancel={() => setDialog(null)}
          onConfirm={() => deleteMutation.mutate(doc.id)}
        />
      ) : null}
    </div>
  )
}

function embedActionLabel(status: EmbedStatus): string {
  switch (status) {
    case 'done':
      return '重建向量'
    case 'failed':
      return '重试向量化'
    case 'running':
      return '向量化中'
    case 'pending':
      return '已排队'
    default:
      return '生成向量'
  }
}

function MetadataRow({ doc }: { doc: DocumentView }) {
  if (doc.collection === '' && doc.tags.length === 0) {
    return null
  }
  return (
    <div className="flex flex-wrap items-center gap-1.5 text-xs">
      {doc.collection !== '' ? <Badge variant="secondary">{doc.collection}</Badge> : null}
      {doc.tags.map((tag) => (
        <Badge key={tag} variant="outline" className="font-normal">
          {tag}
        </Badge>
      ))}
    </div>
  )
}
