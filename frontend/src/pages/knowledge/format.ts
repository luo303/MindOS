import type { DocumentFilters, DocumentSourceType, DocumentStatus, EmbedStatus } from '@/api/types'

/** 列表每页条数，与后端的默认值一致；改这里时后端默认值不用动，因为请求里显式带了 limit。 */
export const PAGE_SIZE = 20

export const emptyFilters: DocumentFilters = { collection: '', tag: '', status: '' }

export const sourceLabel: Record<DocumentSourceType, string> = {
  file: '文件',
  note: '笔记',
  web: '网页',
}

type Tone = 'ok' | 'warn' | 'danger' | 'muted'

export const statusMeta: Record<DocumentStatus, { label: string; tone: Tone }> = {
  pending: { label: '待处理', tone: 'muted' },
  parsing: { label: '解析中', tone: 'warn' },
  indexing: { label: '索引中', tone: 'warn' },
  ready: { label: '已解析', tone: 'ok' },
  failed: { label: '失败', tone: 'danger' },
  cancelling: { label: '取消中', tone: 'muted' },
}

export const statusOptions: { value: DocumentStatus | ''; label: string }[] = [
  { value: '', label: '全部状态' },
  { value: 'ready', label: statusMeta.ready.label },
  { value: 'pending', label: statusMeta.pending.label },
  { value: 'parsing', label: statusMeta.parsing.label },
  { value: 'indexing', label: statusMeta.indexing.label },
  { value: 'failed', label: statusMeta.failed.label },
  { value: 'cancelling', label: statusMeta.cancelling.label },
]

const IN_FLIGHT: DocumentStatus[] = ['pending', 'parsing', 'indexing']

export function isInFlight(status: DocumentStatus): boolean {
  return IN_FLIGHT.includes(status)
}

export const POLL_INTERVAL_MS = 1000

export const embedMeta: Record<EmbedStatus, { label: string; tone: Tone }> = {
  pending: { label: '待向量化', tone: 'muted' },
  running: { label: '向量化中', tone: 'warn' },
  done: { label: '已向量化', tone: 'ok' },
  failed: { label: '向量化失败', tone: 'danger' },
  skipped: { label: '未配置向量模型', tone: 'muted' },
}

export function isEmbedInFlight(status: EmbedStatus): boolean {
  return status === 'pending' || status === 'running'
}

export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

export function formatDate(iso: string): string {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) {
    return iso
  }
  return date.toLocaleString('zh-CN', { hour12: false })
}

/** 去空白、丢空项并按输入顺序去重，与服务端 normalizeTags 一致。 */
export function splitTags(raw: string): string[] {
  const seen = new Set<string>()
  const tags: string[] = []
  for (const piece of raw.split(',')) {
    const tag = piece.trim()
    if (tag === '' || seen.has(tag)) {
      continue
    }
    seen.add(tag)
    tags.push(tag)
  }
  return tags
}

/** 文档正文是否应该按 Markdown 渲染。笔记本身就是 Markdown。 */
export function isMarkdownDocument(doc: {
  mime: string
  title: string
  source_type: string
}): boolean {
  const mime = doc.mime.toLowerCase()
  if (mime === 'text/markdown' || mime === 'text/x-markdown') {
    return true
  }
  if (doc.source_type === 'note') {
    return true
  }
  return /\.(md|markdown)$/i.test(doc.title)
}
