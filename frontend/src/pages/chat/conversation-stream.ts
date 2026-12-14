import type { QueryClient } from '@tanstack/react-query'

import { approvalKeys, streamApprovalBatch, type Approval, type BatchDecision } from '@/api/approvals'
import type { AskHandlers } from '@/api/ask'
import { authQueryKeys, type AuthUser } from '@/api/auth'
import { conversationKeys, sendConversationMessage, type ChatMessage } from '@/api/conversations'
import { ApiError, describeError } from '@/api/errors'

import { applyAgentStatus, pauseTrace, settleTrace } from './agent-progress'
import { applyVerdict, withLiveTurn } from './conversation-state'
import { STOPPED_TEXT, type Turn } from './format'
import { clearApprovalDraft, clearLive, liveControllerOf, liveTurnOf, publishLive } from './live'

type ConversationStream = {
  queryClient: QueryClient
  ownerId: number
  conversationId: number
}

function startLiveTurn({ queryClient, ownerId, conversationId }: ConversationStream, initial: Turn) {
  const controller = new AbortController()
  let current = initial
  publishLive(conversationId, current, controller)

  const patch = (next: (turn: Turn) => Turn) => {
    current = next(current)
    publishLive(conversationId, current, controller)
  }
  const progressHandlers = {
    onAgentStatus: (status) => patch((turn) => applyAgentStatus(turn, status)),
    onRetrieval: (hits) => patch((turn) => {
      const byNumber = new Map([...turn.hits, ...hits].map((item) => [item.n, item]))
      return { ...turn, hits: [...byNumber.values()].sort((first, second) => first.n - second.n) }
    }),
    onDelta: (text) => patch((turn) => ({ ...turn, writing: true, answer: turn.answer + text })),
    onVerdict: (status, reason) => patch((turn) => applyVerdict(turn, status, reason)),
    onCitation: (items) => patch((turn) => ({ ...turn, citations: items })),
    onError: (code, message) => patch((turn) => ({ ...turn, phase: 'failed', error: { code, message } })),
  } satisfies AskHandlers

  function finish() {
    if (liveControllerOf(conversationId) !== controller) return
    const currentOwner = queryClient.getQueryData<AuthUser | null>(authQueryKeys.me)?.id
    if (currentOwner === ownerId) {
      queryClient.setQueryData<Turn[]>(conversationKeys.streamResults(conversationId), (previous) =>
        withLiveTurn(previous ?? [], current).slice(-25),
      )
      void queryClient.invalidateQueries({
        queryKey: conversationKeys.messages(conversationId),
        refetchType: 'none',
      })
    }
    clearLive(conversationId, controller)
  }

  return { controller, patch, progressHandlers, finish }
}

export async function streamConversationTurn(
  context: ConversationStream,
  question: string,
  modelId: number | null,
): Promise<void> {
  const { queryClient, ownerId, conversationId } = context
  const id = Date.now().toString(36) + '-' + Math.random().toString(36).slice(2, 8)
  const { controller, patch, progressHandlers, finish } = startLiveTurn(context, {
    id, question, answer: '', phase: 'streaming', hits: [], citations: [],
  })

  let awaitingApproval = false
  try {
    await sendConversationMessage(
      conversationId,
      { question, chatModelId: modelId ?? undefined },
      {
        ...progressHandlers,
        onDone: (payload) => {
          patch((turn) => {
            const settled = settleTrace(turn, payload.trace)
            return {
              ...(payload.awaiting_approval ? pauseTrace(settled) : settled),
              messageId: payload.user_message_id ?? turn.messageId,
              done: payload,
              phase: turn.phase === 'streaming' ? 'settled' : turn.phase,
            }
          })
          if (payload.awaiting_approval) {
            awaitingApproval = true
            void queryClient.invalidateQueries({ queryKey: approvalKeys.conversation(conversationId) })
          }
          void queryClient.invalidateQueries({ queryKey: conversationKeys.list(ownerId) })
        },
      },
      controller.signal,
    )
  } catch (error) {
    const aborted = error instanceof ApiError && error.kind === 'aborted'
    patch((turn) => {
      if (aborted) {
        return pauseTrace({ ...turn, phase: 'settled', answer: turn.answer === '' ? STOPPED_TEXT : turn.answer })
      }
      return { ...turn, phase: 'failed', error: { code: 'client', message: describeError(error) } }
    })
  } finally {
    // 保留审批前的 live turn，切回会话时继续展示正文。
    if (!awaitingApproval) finish()
  }
}

export async function streamApprovalTurn(
  context: ConversationStream,
  { approval, batchId, decisions, turns, messages, onError }: {
    approval: Approval
    batchId: number
    decisions: BatchDecision[]
    turns: Turn[]
    messages: ChatMessage[] | undefined
    onError: (message: string) => void
  },
): Promise<void> {
  const { queryClient, ownerId, conversationId } = context
  const previousPause = liveTurnOf(conversationId)
  const messageId = approval.user_message_id ?? undefined
  const partial = approval.partial_answer ?? ''
  const local = turns.find((turn) => turn.messageId === messageId)
  const base = previousPause ?? local
  const question = base?.question ?? messages?.find((message) => message.id === messageId)?.content ?? '审批操作'
  const { controller, patch, progressHandlers, finish } = startLiveTurn(context, {
    ...(base ?? { id: 'approval-' + approval.id, hits: [], citations: [] }),
    messageId,
    question,
    answer: partial.startsWith(base?.answer ?? '') ? partial : (base?.answer ?? '') || partial,
    phase: 'streaming',
    writing: false,
    done: undefined,
    error: undefined,
  })
  let awaitingApproval = false
  let receivedTerminal = false

  try {
    await streamApprovalBatch(batchId, decisions, {
      ...progressHandlers,
      onDone: (payload) => {
        receivedTerminal = true
        awaitingApproval = payload.awaiting_approval === true
        clearApprovalDraft(batchId)
        patch((turn) => {
          const settled = settleTrace(turn, payload.trace)
          return {
            ...(awaitingApproval ? pauseTrace(settled) : settled),
            messageId: payload.user_message_id ?? turn.messageId,
            done: payload,
            phase: turn.phase === 'failed' ? 'failed' : 'settled',
          }
        })
        void queryClient.invalidateQueries({ queryKey: approvalKeys.conversation(conversationId) })
        void queryClient.invalidateQueries({ queryKey: conversationKeys.list(ownerId) })
      },
      onError: (code, message) => {
        progressHandlers.onError(code, message)
        onError(message)
      },
    }, controller.signal)
    if (!receivedTerminal) throw new Error('审批连接已断开，请刷新状态后重试')
  } catch (error) {
    const aborted = error instanceof ApiError && error.kind === 'aborted'
    if (!receivedTerminal) {
      // 断流后保留审批前的暂停状态，等待持久化批次刷新。
      if (previousPause?.done?.awaiting_approval) {
        publishLive(conversationId, previousPause, controller)
        awaitingApproval = true
      } else {
        clearLive(conversationId, controller)
      }
    }
    if (!aborted) onError(describeError(error))
  } finally {
    if (!awaitingApproval) {
      finish()
      void queryClient.invalidateQueries({ queryKey: conversationKeys.messages(conversationId) })
    }
    void queryClient.invalidateQueries({ queryKey: approvalKeys.conversation(conversationId) })
  }
}
