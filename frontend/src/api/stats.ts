import { apiRequest } from '@/api/client'

export type OverviewStats = {
  documents: {
    total: number
    ready: number
    pending: number
    failed: number
    trend_14d: number[]
  }
  todos: {
    open: number
    in_progress: number
    done_today: number
    total: number
  }
  memories: {
    total: number
    pending_candidates: number
    auto_ratio: number
  }
  conversations: {
    total: number
    today: number
  }
  qa: {
    total_14d: number
    answered_ratio: number
    avg_latency_ms: number
  }
}

export type QASeriesPoint = {
  date: string
  answered: number
  refused: number
  ungrounded: number
  avg_latency_ms: number
  tokens: number
}

export type KnowledgeStats = {
  by_collection: Array<{ name: string; count: number }>
  by_tag: Array<{ name: string; count: number }>
  embedding_coverage: number
  total_chunks: number
  chunk_token_histogram: Array<{ range: string; count: number }>
}

export type MemoryStatsDetail = {
  by_category: Array<{ category: string; count: number }>
  by_source_weekly: Array<{ week: string; chat: number; manual: number }>
  pending_candidates: number
}

export type ActivityItem = {
  type: 'document_imported' | 'memory_created' | 'todo_completed' | 'conversation_started'
  title: string
  at: string
  link: string
}

export const statsKeys = {
  overview: ['stats', 'overview'] as const,
  qa: (days: number) => ['stats', 'qa', days] as const,
  knowledge: ['stats', 'knowledge'] as const,
  memory: ['stats', 'memory'] as const,
  activity: (limit: number) => ['activity', limit] as const,
}

const emptyOverview: OverviewStats = {
  documents: { total: 0, ready: 0, pending: 0, failed: 0, trend_14d: [] },
  todos: { open: 0, in_progress: 0, done_today: 0, total: 0 },
  memories: { total: 0, pending_candidates: 0, auto_ratio: 0 },
  conversations: { total: 0, today: 0 },
  qa: { total_14d: 0, answered_ratio: 0, avg_latency_ms: 0 },
}

// 统计接口是新增能力：旧后端或测试替身可能没有这些字段，
// 兜底集中在 API 层，页面只面对完整形状。
export async function fetchOverviewStats(signal?: AbortSignal): Promise<OverviewStats> {
  const raw = await apiRequest<Partial<OverviewStats>>('/stats/overview', { signal })
  return {
    documents: { ...emptyOverview.documents, ...raw.documents },
    todos: { ...emptyOverview.todos, ...raw.todos },
    memories: { ...emptyOverview.memories, ...raw.memories },
    conversations: { ...emptyOverview.conversations, ...raw.conversations },
    qa: { ...emptyOverview.qa, ...raw.qa },
  }
}

export async function fetchQASeries(days = 14, signal?: AbortSignal): Promise<{ series: QASeriesPoint[] }> {
  const raw = await apiRequest<{ series?: QASeriesPoint[] }>(`/stats/qa?days=${days}`, { signal })
  return { series: Array.isArray(raw.series) ? raw.series : [] }
}

export async function fetchKnowledgeStats(signal?: AbortSignal): Promise<KnowledgeStats> {
  const raw = await apiRequest<Partial<KnowledgeStats>>('/stats/knowledge', { signal })
  return {
    by_collection: Array.isArray(raw.by_collection) ? raw.by_collection : [],
    by_tag: Array.isArray(raw.by_tag) ? raw.by_tag : [],
    embedding_coverage: typeof raw.embedding_coverage === 'number' ? raw.embedding_coverage : 0,
    total_chunks: typeof raw.total_chunks === 'number' ? raw.total_chunks : 0,
    chunk_token_histogram: Array.isArray(raw.chunk_token_histogram) ? raw.chunk_token_histogram : [],
  }
}

export async function fetchMemoryStats(signal?: AbortSignal): Promise<MemoryStatsDetail> {
  const raw = await apiRequest<Partial<MemoryStatsDetail>>('/stats/memory', { signal })
  return {
    by_category: Array.isArray(raw.by_category) ? raw.by_category : [],
    by_source_weekly: Array.isArray(raw.by_source_weekly) ? raw.by_source_weekly : [],
    pending_candidates: typeof raw.pending_candidates === 'number' ? raw.pending_candidates : 0,
  }
}

export async function fetchActivity(limit = 50, signal?: AbortSignal): Promise<{ items: ActivityItem[] }> {
  const raw = await apiRequest<{ items?: ActivityItem[] }>(`/activity?limit=${limit}`, { signal })
  return { items: Array.isArray(raw.items) ? raw.items : [] }
}
