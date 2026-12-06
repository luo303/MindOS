import { skipToken, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { useSearchParams } from 'react-router'

import { approvalKeys, fetchConversationApprovals, type BatchDecision } from '@/api/approvals'
import { authQueryKeys, type AuthUser } from '@/api/auth'
import { chatModelKeys, fetchChatModels } from '@/api/chat-models'
import {
  conversationKeys,
  createConversation,
  deleteConversation,
  fetchConversations,
  fetchMessages,
  type Conversation,
} from '@/api/conversations'
import { describeError } from '@/api/errors'
import { memoryKeys } from '@/api/memory'
import { fetchMCPConnections, mcpKeys } from '@/api/mcp'

import { ChatWorkspace, type ConversationMenu } from './chat/chat-workspace'
import {
  readStoredConversationId,
  readStoredModelId,
  rememberConversationId,
  rememberModelId,
  turnsFromMessages,
  withLiveTurn,
  withStreamResults,
} from './chat/conversation-state'
import { streamApprovalTurn, streamConversationTurn } from './chat/conversation-stream'
import type { Turn } from './chat/format'
import {
  clearLive,
  clearApprovalDraft,
  liveControllerOf,
  liveTurnOf,
  subscribeLive,
} from './chat/live'

export function ChatPage() {
  const queryClient = useQueryClient()
  const ownerId = queryClient.getQueryData<AuthUser | null>(authQueryKeys.me)?.id
  const [searchParams] = useSearchParams()
  const modelsQuery = useQuery({
    queryKey: chatModelKeys.all,
    queryFn: ({ signal }) => fetchChatModels(signal),
    staleTime: 30_000,
  })
  const models = useMemo(() => modelsQuery.data ?? [], [modelsQuery.data])

  const [selectedId, setSelectedId] = useState<number | null>(() => readStoredModelId())
  const fallbackModel = models.find((model) => model.is_default) ?? models[0]
  if (fallbackModel && !models.some((model) => model.id === selectedId)) {
    setSelectedId(fallbackModel.id)
  }

  const [activeId, setActiveId] = useState<number | null>(() => {
    const sourceId = Number(searchParams.get('conversation'))
    return Number.isSafeInteger(sourceId) && sourceId > 0 ? sourceId : readStoredConversationId()
  })
  const [creating, setCreating] = useState(false)
  const [mcpSelection, setMCPSelection] = useState<{ conversationId: number | null; ids: number[] } | null>(null)
  const mcpQuery = useQuery({
    queryKey: mcpKeys.all,
    queryFn: ({ signal }) => fetchMCPConnections(signal),
    retry: false,
  })
  const mcpConnections = (mcpQuery.data?.items ?? []).filter(
    (connection) => connection.enabled && connection.tools.some((tool) => tool.policy !== 'disabled'),
  )
  const selectedMCPIds = mcpSelection?.conversationId === activeId
    ? mcpSelection.ids.filter((id) => mcpConnections.some((connection) => connection.id === id))
    : []
  const liveTurn = useSyncExternalStore(
    subscribeLive,
    () => liveTurnOf(activeId),
    () => null,
  )
  // 只代表“当前会话正在生成”；别的会话在生成不应该阻塞这里。
  const generating = creating || liveTurn?.phase === 'streaming'
  const [sidebarOpen, setSidebarOpen] = useState(false)
  const [contextMenu, setContextMenu] = useState<ConversationMenu | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<number | null>(null)
  const [decisionError, setDecisionError] = useState<{ conversationId: number; message: string } | null>(null)
  const [createError, setCreateError] = useState('')
  const creatingRef = useRef(false)
  const activeIdRef = useRef(activeId)
  // 用户主动点“新对话”后进入空白草稿，不要被自动选择逻辑选回旧会话。
  const [isDraft, setIsDraft] = useState(false)
  const deleteMutation = useMutation({
    mutationFn: (conversationId: number) => deleteConversation(conversationId),
    onSuccess: (_result, conversationId) => {
      queryClient.removeQueries({ queryKey: conversationKeys.messages(conversationId) })
      queryClient.removeQueries({ queryKey: conversationKeys.streamResults(conversationId) })
      void queryClient.invalidateQueries({ queryKey: memoryKeys.candidates })
      void queryClient.invalidateQueries({ queryKey: memoryKeys.preferences })
      // 先把它从列表缓存里移除，避免 activeId 置空后自动选回刚删掉的会话。
      queryClient.setQueryData<Conversation[]>(conversationKeys.all, (old) =>
        old?.filter((conv) => conv.id !== conversationId),
      )
      setActiveId((current) => (current === conversationId ? null : current))
      // 删除当前会话后允许自动选下一条；如果删的是别的，不影响当前。
      if (activeId === conversationId) {
        setIsDraft(false)
        rememberConversationId(null)
      }
      setDeleteTarget(null)
      setContextMenu(null)
      void queryClient.invalidateQueries({ queryKey: conversationKeys.all, exact: true })
    },
  })

  const conversationsQuery = useQuery({
    queryKey: conversationKeys.all,
    queryFn: ({ signal }) => fetchConversations(signal),
    enabled: models.length > 0,
    staleTime: 10_000,
  })
  if (conversationsQuery.isSuccess && models.length > 0) {
    const list = conversationsQuery.data
    if (list.length === 0 && activeId !== null) {
      setActiveId(null)
    } else if (list.length > 0 && (activeId === null ? !isDraft : !list.some((conv) => conv.id === activeId))) {
      setActiveId(list[0].id)
    }
  }

  // 点击任意位置/按 Esc 关闭右键菜单。
  useEffect(() => {
    if (!contextMenu) {
      return
    }
    const close = () => setContextMenu(null)
    const escape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') close()
    }
    window.addEventListener('mousedown', close)
    window.addEventListener('keydown', escape)
    return () => {
      window.removeEventListener('mousedown', close)
      window.removeEventListener('keydown', escape)
    }
  }, [contextMenu])

  const messagesQuery = useQuery({
    queryKey: conversationKeys.messages(activeId ?? 0),
    queryFn: ({ signal }) => fetchMessages(activeId ?? 0, signal),
    enabled: activeId !== null,
    staleTime: 5_000,
  })
  const { data: streamResults } = useQuery<Turn[]>({
    queryKey: conversationKeys.streamResults(activeId ?? 0),
    queryFn: skipToken,
  })

  // 审批是会话历史的一部分：按 user_message_id 挂回对应轮次。
  const approvalsQuery = useQuery({
    queryKey: approvalKeys.conversation(activeId ?? 0),
    queryFn: ({ signal }) => fetchConversationApprovals(activeId ?? 0, signal),
    enabled: activeId !== null,
    staleTime: 5_000,
    refetchInterval: ({ state }) => state.data?.some((item) => item.batch_status === 'resuming') ? 3_000 : false,
  })
  const approvals = useMemo(() => approvalsQuery.data ?? [], [approvalsQuery.data])
  const pendingApproval = approvals.find((item) => item.batch_id &&
    (item.batch_status === 'pending' || item.batch_status === 'resuming' || item.batch_status === 'retryable')) ?? null
  const pendingBatch = pendingApproval?.batch_id
    ? approvals.filter((item) => item.batch_id === pendingApproval.batch_id)
      .sort((first, second) => (first.batch_position ?? 0) - (second.batch_position ?? 0))
    : null
  const history = useMemo(
    () => withStreamResults(turnsFromMessages(messagesQuery.data ?? []), streamResults ?? []),
    [messagesQuery.data, streamResults],
  )
  const partialAnswer = pendingApproval?.partial_answer?.trim()
  const turns = liveTurn ? withLiveTurn(history, liveTurn) : partialAnswer
    ? history.map((turn) => turn.messageId === pendingApproval?.user_message_id && turn.answer === ''
      ? { ...turn, answer: partialAnswer }
      : turn)
    : history

  function decide(decisions: BatchDecision[]) {
    const batchId = pendingApproval?.batch_id
    if (!pendingApproval || !batchId) return

    const conversationId = pendingApproval.conversation_id ?? activeId
    if (conversationId === null || liveTurnOf(conversationId)?.phase === 'streaming') return

    setDecisionError(null)
    void streamApprovalTurn({ queryClient, ownerId, conversationId }, {
      approval: pendingApproval,
      batchId,
      decisions,
      turns,
      messages: messagesQuery.data,
      onError: (message) => {
        if (activeIdRef.current === conversationId) {
          setDecisionError({ conversationId, message })
        }
      },
    })
  }

  useEffect(() => {
    activeIdRef.current = activeId
    rememberConversationId(activeId)
  }, [activeId])

  // 审批也可能在任务页/另一个标签页被处理；当 approval 已不再 pending 时，
  // 清掉聊天页里停留的审批前 live turn，避免回来看到过期的“待审批”正文。
  useEffect(() => {
    const batchId = liveTurn?.done?.approval_batch_id
    if (!batchId || activeId === null || !liveTurn?.done?.awaiting_approval) {
      return
    }
    const approval = approvals.find((item) => item.batch_id === batchId)
    if (!approval || ['pending', 'resuming', 'retryable'].includes(approval.batch_status ?? '')) {
      return
    }
    const controller = liveControllerOf(activeId)
    if (!controller) {
      return
    }
    clearLive(activeId, controller)
    clearApprovalDraft(batchId)
    // 当前页面还在看这个会话，直接取回审批后的最终消息；
    // 若这里只标脏，live 被清掉后会短暂只剩审批前正文。
    void queryClient.invalidateQueries({
      queryKey: conversationKeys.messages(activeId),
    })
  }, [activeId, approvals, liveTurn, queryClient])

  const chooseModel = (id: number) => {
    setSelectedId(id)
    rememberModelId(id)
  }

  const startNewConversation = () => {
    if (generating || activeId === null) {
      return
    }
    setIsDraft(true)
    setMCPSelection(null)
    rememberConversationId(null)
    setActiveId(null)
    setCreateError('')
    setSidebarOpen(false)
  }

  const run = async (question: string, mcpIds: number[]) => {
    let conversationId = activeId
    // 空白草稿不落库；用户发出第一句话时才创建会话。
    if (conversationId === null) {
      if (creatingRef.current) {
        return
      }
      creatingRef.current = true
      setCreating(true)
      try {
        const conv = await createConversation()
        conversationId = conv.id
        setIsDraft(false)
        setCreateError('')
        setActiveId(conv.id)
        queryClient.setQueryData<Conversation[]>(conversationKeys.all, (old) =>
          old ? [conv, ...old] : [conv],
        )
      } catch (error) {
        setCreateError(describeError(error))
        setCreating(false)
        creatingRef.current = false
        return
      }
      creatingRef.current = false
      setCreating(false)
    }

    await streamConversationTurn({ queryClient, ownerId, conversationId }, question, selectedId, mcpIds)
  }

  const submit = (raw: string) => {
    const question = raw.trim()
    if (question === '' || generating || pendingApproval || liveTurnOf(activeId)?.done?.awaiting_approval) {
      return
    }
    setMCPSelection(null)
    void run(question, selectedMCPIds)
  }

  const stop = () => {
    if (activeId !== null) {
      liveControllerOf(activeId)?.abort()
    }
  }

  function selectConversation(id: number) {
    if (id !== activeId) setMCPSelection(null)
    setIsDraft(false)
    setActiveId(id)
    setSidebarOpen(false)
  }

  const noModel = modelsQuery.isSuccess && models.length === 0
  const conversations = conversationsQuery.data ?? []
  const activeConversation = conversations.find((conv) => conv.id === activeId) ?? null
  const showEmpty =
    turns.length === 0 &&
    !generating &&
    !createError &&
    !pendingApproval &&
    (activeId === null || (messagesQuery.isSuccess && !messagesQuery.isError))

  return (
    <ChatWorkspace
      activeId={activeId}
      activeConversation={activeConversation}
      conversations={conversations}
      conversationsQuery={conversationsQuery}
      models={models}
      modelsQuery={modelsQuery}
      selectedId={selectedId}
      chooseModel={chooseModel}
      turns={turns}
      messagesQuery={messagesQuery}
      generating={generating}
      showEmpty={showEmpty}
      noModel={noModel}
      createError={createError}
      pendingApproval={pendingApproval}
      pendingBatch={pendingBatch}
      mcpReceipts={approvals.filter((item) => item.mcp_target && item.batch_id !== pendingApproval?.batch_id)}
      mcpConnections={mcpConnections}
      selectedMCPIds={selectedMCPIds}
      selectMCP={(ids) => setMCPSelection({ conversationId: activeId, ids })}
      awaitingApproval={liveTurn?.done?.awaiting_approval === true}
      decisionError={decisionError?.conversationId === activeId ? decisionError.message : ''}
      decide={decide}
      submit={submit}
      stop={stop}
      startNewConversation={startNewConversation}
      onSelectConversation={selectConversation}
      sidebarOpen={sidebarOpen}
      setSidebarOpen={setSidebarOpen}
      contextMenu={contextMenu}
      setContextMenu={setContextMenu}
      deleteTarget={deleteTarget}
      setDeleteTarget={setDeleteTarget}
      deleteMutation={deleteMutation}
    />
  )
}
