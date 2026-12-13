import type { ChatMessage } from '@/api/conversations'
import type { AskVerdict } from '@/api/types'

import { REFUSAL_TEXT, WITHDRAWN_TEXT, type Turn } from './format'

/** 选中的模型存本地：这是"本机偏好"，不该占一个后端字段。 */
const MODEL_STORAGE_KEY = 'mindos.chat.modelId'
const CONVERSATION_STORAGE_KEY = 'mindos.chat.conversationId'

function readStoredId(key: string): number | null {
  try {
    return parseStoredId(localStorage.getItem(key))
  } catch {
    return null
  }
}

function parseStoredId(value: string | null): number | null {
  const id = Number(value)
  return Number.isSafeInteger(id) && id > 0 ? id : null
}

export function readStoredModelId(): number | null {
  return readStoredId(MODEL_STORAGE_KEY)
}

export function readStoredConversationId(ownerId: number): number | null {
  try {
    const stored = localStorage.getItem(`${CONVERSATION_STORAGE_KEY}.${ownerId}`)
    // 老版本只存一个 ID。会话页会用当前账号的会话列表校验它。
    return parseStoredId(stored ?? localStorage.getItem(CONVERSATION_STORAGE_KEY))
  } catch {
    return null
  }
}

export function rememberModelId(id: number) {
  try {
    localStorage.setItem(MODEL_STORAGE_KEY, String(id))
  } catch {
    // 无法访问 localStorage 时仍可切换当前模型。
  }
}

export function rememberConversationId(ownerId: number, id: number | null) {
  try {
    // 空值表示该账号已清除选择，读取时无需再回退到旧键。
    localStorage.setItem(`${CONVERSATION_STORAGE_KEY}.${ownerId}`, id === null ? '' : String(id))
  } catch {
    // 隐私模式存不了不影响当前会话。
  }
}

/**
 * 把后端的 messages 还原成界面上的"一问一答"。
 *
 * 后端一条消息一行；界面按 user 开新 turn，紧随其后的 assistant 填进 answer。
 */
export function turnsFromMessages(messages: ChatMessage[]): Turn[] {
  const turns: Turn[] = []
  let current: Turn | null = null
  for (const message of messages) {
    if (message.role === 'user') {
      current = {
        id: 'msg-' + message.id,
        messageId: message.id,
        question: message.content,
        answer: '',
        phase: 'settled',
        hits: [],
        citations: [],
      }
      turns.push(current)
      continue
    }
    if (!current) {
      continue
    }
    current.answer = message.content
    // 后端正常返回数组；这里再兜一层，避免旧缓存/旧版本把 base64 字符串
    // 塞进来时整页崩在 citations.map。
    current.citations = Array.isArray(message.citations) ? message.citations : []
    // 旧消息没有 trace：保持现状，不渲染空的时间线。
    if (message.trace && Array.isArray(message.trace.items) && message.trace.items.length > 0) {
      current.trace = message.trace
    }
    if (message.error_code) {
      current.phase = 'failed'
      current.error = {
        code: message.error_code,
        message: message.error_message ?? '模型返回失败',
      }
    } else {
      current.phase = 'settled'
    }
  }
  return turns
}

/** 把正在生成的本地轮次合并进历史，避免切页回来后看到旧的用户消息。 */
export function withLiveTurn(turns: Turn[], live: Turn): Turn[] {
  let index = turns.findIndex((turn) =>
    turn.id === live.id || (live.messageId !== undefined && turn.messageId === live.messageId),
  )
  const last = turns.at(-1)
  if (
    index < 0 && live.messageId === undefined && last?.messageId !== undefined &&
    last.phase === 'settled' && last.answer === '' && last.question === live.question
  ) {
    index = turns.length - 1
  }
  if (index < 0) {
    return [...turns, live]
  }
  const merged = {
    ...live,
    messageId: live.messageId ?? turns[index].messageId,
  }
  return turns.map((turn, i) => (i === index ? merged : turn))
}

export function withStreamResults(history: Turn[], results: Turn[]): Turn[] {
  const firstMessageId = history[0]?.messageId
  const byMessageId = new Map(history.map((turn) => [turn.messageId, turn]))
  return results.reduce((turns, result) => {
    if (firstMessageId !== undefined && result.messageId !== undefined && result.messageId < firstMessageId) {
      return turns
    }
    const stored = byMessageId.get(result.messageId)
    const view = result.phase === 'settled' && stored?.phase === 'settled' && stored.answer
      ? { ...result, answer: stored.answer, citations: stored.citations }
      : result
    return withLiveTurn(turns, view)
  }, history)
}

export function applyVerdict(turn: Turn, status: AskVerdict, reason: string): Turn {
  switch (status) {
    case 'refused':
      return { ...turn, verdict: status, reason, phase: 'refused', answer: turn.answer || REFUSAL_TEXT }
    case 'ungrounded':
      return { ...turn, verdict: status, reason, phase: 'withdrawn', answer: WITHDRAWN_TEXT }
    default:
      return { ...turn, verdict: status, reason }
  }
}
