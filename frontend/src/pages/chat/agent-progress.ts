import type {
  AgentProgressStats,
  AgentStatus,
  AgentTrace,
  AgentTraceItem,
  AgentTraceStatus,
} from '@/api/types'

import type { LiveTrace, Turn } from './format'

/** 时间线面板要展示的视图：live 统计优先，否则回落到收尾快照。 */
export type TraceView = {
  rounds: number
  toolCalls: number
  elapsedMS: number
  items: AgentTraceItem[]
}

function liveOf(turn: Turn): LiveTrace {
  if (turn.liveTrace) return turn.liveTrace
  if (turn.trace) {
    return {
      items: turn.trace.items,
      stats: { rounds: turn.trace.rounds, tool_calls: turn.trace.tool_calls, elapsed_ms: turn.trace.elapsed_ms },
    }
  }
  return { items: [] }
}

function statsOr(items: AgentTraceItem[], stats?: AgentProgressStats, trace?: AgentTrace): AgentProgressStats {
  return {
    rounds: stats?.rounds ?? trace?.rounds ?? Math.max(0, ...items.map((item) => item.iteration ?? 0)),
    tool_calls: stats?.tool_calls ?? trace?.tool_calls ?? items.filter((item) => item.kind === 'tool').length,
    elapsed_ms: stats?.elapsed_ms ?? trace?.elapsed_ms ?? 0,
  }
}

export function traceView(turn: Turn): TraceView | null {
  const live = turn.liveTrace
  const items = live?.items ?? turn.trace?.items ?? []
  if (items.length === 0) {
    return null
  }
  const stats = statsOr(items, live?.stats, turn.trace)
  return { rounds: stats.rounds, toolCalls: stats.tool_calls, elapsedMS: stats.elapsed_ms, items }
}

/**
 * 有工具调用的轮次，模型把"我先查一下"这类正文也流进了 delta；
 * thinking 事件到达时把这段刚流出的文本从回答末尾撤回，移进时间线。
 */
function removeStreamedText(turn: Turn, text: string): Turn {
  const answer = turn.answer.trimEnd()
  if (!text || !answer.endsWith(text)) {
    return turn
  }
  return { ...turn, answer: answer.slice(0, answer.length - text.length).trimEnd() }
}

function isThinkingSource(source?: AgentStatus['source']): boolean {
  return source === 'reasoning'
}

function appendThinkingDelta(turn: Turn, event: AgentStatus): Turn {
  const text = event.text ?? ''
  if (!text || !isThinkingSource(event.source)) return turn
  const live = liveOf(turn)
  const matches = (item: AgentTraceItem) =>
    item.kind === 'thinking' && item.source === event.source && item.iteration === event.iteration
  const index = live.items.reduce((found, item, position) => matches(item) ? position : found, -1)
  // 空白不能单独开始一段思考，但已开始的段落需要保留原有分隔符。
  if (index < 0 && !text.trim()) return turn
  const items: AgentTraceItem[] = index < 0
    ? [...live.items, {
      kind: 'thinking', iteration: event.iteration, source: event.source, text,
    } satisfies AgentTraceItem]
    : live.items.map((item, position) =>
      position === index ? { ...item, text: (item.text ?? '') + text } : item)
  return {
    ...turn,
    writing: false,
    liveTrace: { stats: event.stats ?? live.stats, items },
  }
}

/** 整段 thinking 覆盖同轮同来源的临时增量，避免前端拼接出重复文本。 */
function replaceThinkingDelta(turn: Turn, event: AgentStatus): Turn {
  if (!isThinkingSource(event.source) || !turn.liveTrace) return turn
  const hasDelta = turn.liveTrace.items.some((item) =>
    item.kind === 'thinking' && item.source === event.source && item.iteration === event.iteration)
  if (!hasDelta) return turn
  return {
    ...turn,
    liveTrace: {
      ...turn.liveTrace,
      items: turn.liveTrace.items.filter((item) =>
        !(item.kind === 'thinking' && item.source === event.source && item.iteration === event.iteration)),
    },
  }
}

export function applyAgentStatus(turn: Turn, event: AgentStatus): Turn {
  switch (event.kind) {
    case 'thinking_delta':
      return appendThinkingDelta(turn, event)
    case 'thinking': {
      const text = event.text?.trim()
      if (!text) return turn
      const withoutDelta = replaceThinkingDelta(turn, event)
      const base = event.source === 'content' ? removeStreamedText(withoutDelta, text) : withoutDelta
      const live = liveOf(base)
      return {
        ...base,
        writing: false,
        liveTrace: {
          stats: event.stats ?? live.stats,
          items: [...live.items, { kind: 'thinking', iteration: event.iteration, source: event.source, text }],
        },
      }
    }
    case 'tool_started': {
      if (!event.call_id || !event.tool) return turn
      const live = liveOf(turn)
      // 重复的开始事件不重复插入：时间线按 call_id 去重。
      if (live.items.some((item) => item.kind === 'tool' && item.call_id === event.call_id)) {
        return turn
      }
      return {
        ...turn,
        writing: false,
        liveTrace: {
          stats: event.stats ?? live.stats,
          items: [...live.items, {
            kind: 'tool',
            call_id: event.call_id,
            tool: event.tool,
            iteration: event.iteration,
            arguments: event.arguments,
            status: 'running',
          }],
        },
      }
    }
    case 'tool_ended': {
      if (!event.call_id || !event.tool) return turn
      const live = liveOf(turn)
      const ended: AgentTraceItem = {
        kind: 'tool',
        call_id: event.call_id,
        tool: event.tool,
        iteration: event.iteration,
        status: event.status ?? 'ok',
        summary: event.summary,
        detail: event.detail,
        duration_ms: event.duration_ms,
      }
      const index = live.items.findIndex((item) => item.kind === 'tool' && item.call_id === event.call_id)
      const items = index < 0
        ? [...live.items, ended]
        : live.items.map((item, position) => {
            if (position !== index) return item
            return {
              ...item,
              ...ended,
              // 结束事件通常不带参数；保留开始事件里的预览。
              arguments: item.arguments,
              summary: event.summary ?? item.summary,
              detail: event.detail ?? item.detail,
              duration_ms: event.duration_ms ?? item.duration_ms,
            }
          })
      return { ...turn, liveTrace: { stats: event.stats ?? live.stats, items } }
    }
    default:
      return turn
  }
}

/** done 快照为准；旧后端没有 trace 时把 live 累积固化成快照，避免丢失。 */
export function settleTrace(turn: Turn, trace?: AgentTrace): Turn {
  if (trace) {
    return { ...turn, trace, liveTrace: undefined }
  }
  const live = turn.liveTrace
  if (!live) return turn
  if (live.items.length === 0) {
    return { ...turn, liveTrace: undefined }
  }
  const stats = statsOr(live.items, live.stats)
  return {
    ...turn,
    trace: {
      rounds: stats.rounds,
      tool_calls: stats.tool_calls,
      elapsed_ms: stats.elapsed_ms,
      items: live.items,
    },
    liveTrace: undefined,
  }
}

function pauseItems(items: AgentTraceItem[]): AgentTraceItem[] {
  return items.map((item) => item.kind === 'tool' && item.status === 'running'
    ? { ...item, status: 'paused' as const }
    : item)
}

/** 审批暂停或用户停止：仍在执行的工具不再转圈，标记为已暂停。 */
export function pauseTrace(turn: Turn): Turn {
  if (turn.liveTrace) {
    return { ...turn, liveTrace: { ...turn.liveTrace, items: pauseItems(turn.liveTrace.items) } }
  }
  if (!turn.trace) return turn
  return { ...turn, trace: { ...turn.trace, items: pauseItems(turn.trace.items) } }
}

const toolLabels: Readonly<Record<string, string>> = {
  search_memory: '查找相关记忆',
  search_knowledge: '搜索知识库',
  query_knowledge: '查询知识库信息',
  list_todos: '查看待办',
  create_todo: '创建待办',
  update_todo: '修改待办',
  delete_todo: '删除待办',
}

export function toolLabel(tool: string): string {
  if (tool.startsWith('mcp_')) return '调用外部 MCP 工具'
  return Object.hasOwn(toolLabels, tool) ? toolLabels[tool] : '调用工具'
}

export function toolStatusLabel(status?: AgentTraceStatus): string {
  switch (status) {
    case 'running':
      return '进行中'
    case 'ok':
      return '完成'
    case 'failed':
      return '失败'
    case 'rejected':
      return '已拒绝'
    case 'invalid':
      return '参数无效'
    case 'unavailable':
      return '不可用'
    case 'paused':
      return '已暂停'
    default:
      return ''
  }
}

/** 顶部时间线标题在流式过程中的当前阶段。 */
export function streamStatusLabel(turn: Turn): string {
  if (turn.phase !== 'streaming') return ''
  if (turn.writing) return '正在输出回答'
  const items = traceView(turn)?.items ?? []
  const running = [...items].reverse().find((item) => item.kind === 'tool' && item.status === 'running')
  if (running?.tool) return `正在${toolLabel(running.tool)}`
  return items.length === 0 ? '准备回答' : '继续处理'
}
