import { streamSSE, type AskHandlers } from '@/api/ask'
import { apiRequest } from '@/api/client'

export type ApprovalStatus = 'pending' | 'approved' | 'rejected' | 'completed' | 'expired' | 'failed'
export type Decision = 'approve' | 'reject'
export type BatchDecision = { approval_id: number; decision: Decision }

export type Approval = {
  id: number
  batch_id?: number
  batch_position?: number
  batch_size?: number
  batch_status?: 'pending' | 'resuming' | 'retryable' | 'continued' | 'completed' | 'failed' | 'expired'
  decision?: Decision
  conversation_id?: number | null
  user_message_id?: number | null
  chat_model_id?: number | null
  tool_name: string
  arguments: Record<string, unknown>
  summary: string
  status: ApprovalStatus
  expires_at: string
  decided_at?: string | null
  result: Record<string, unknown>
  /** 审批前已经流出的正文；审批 pending 时用于恢复页面。 */
  partial_answer?: string
  created_at: string
  updated_at: string
}

export const approvalKeys = {
  conversation: (conversationId: number) => ['approvals', 'conversation', conversationId] as const,
}

export async function fetchConversationApprovals(
  conversationId: number,
  signal?: AbortSignal,
): Promise<Approval[]> {
  const data = await apiRequest<{ items: Approval[] | null }>(
    '/approvals?conversation_id=' + conversationId + '&status=all',
    { signal },
  )
  return data.items ?? []
}

/** 审批后从 checkpoint 恢复，delta 与普通问答同形，直接续到会话里。 */
export function streamApprovalDecision(
  id: number,
  decision: Decision,
  handlers: AskHandlers,
  signal?: AbortSignal,
): Promise<void> {
  return streamSSE(
    '/approvals/' + id + '/decision',
    { decision },
    handlers,
    signal,
  )
}

export function streamApprovalBatch(id: number, decisions: BatchDecision[], handlers: AskHandlers, signal?: AbortSignal) {
  return streamSSE(`/approval-batches/${id}/decisions`, { decisions }, handlers, signal)
}
