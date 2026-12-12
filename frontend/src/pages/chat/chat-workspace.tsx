import type { UseQueryResult } from '@tanstack/react-query'
import { Menu, MessageSquare, Plus, Trash2, Sparkles } from 'lucide-react'
import { useEffect } from 'react'
import { Link, useSearchParams } from 'react-router'

import type { Approval, BatchDecision } from '@/api/approvals'
import type { Conversation } from '@/api/conversations'
import { describeError } from '@/api/errors'
import type { ChatModel } from '@/api/types'
import { DeleteConfirmDialog } from '@/components/delete-confirm-dialog'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'

import { MemoryPanel } from './memory-panel'
import { ApprovalBatchPanel, MCPApprovalDetails } from './approval-batch'
import { ChatComposer } from './chat-composer'
import type { Turn } from './format'
import { MessageViewport } from './message-viewport'
import { ModelSelect } from './model-select'
import { TurnCard } from './turn-card'

type QueryStatus = Pick<UseQueryResult, 'isPending' | 'isError' | 'error'>
type RetryableQueryStatus = QueryStatus & Pick<UseQueryResult, 'isFetching' | 'refetch'>

export type ConversationMenu = { id: number; x: number; y: number }

type Props = {
  activeId: number | null
  activeConversation: Conversation | null
  conversations: Conversation[]
  conversationsQuery: QueryStatus
  models: ChatModel[]
  modelsQuery: RetryableQueryStatus
  selectedId: number | null
  chooseModel: (id: number) => void
  turns: Turn[]
  messagesQuery: RetryableQueryStatus
  generating: boolean
  showEmpty: boolean
  noModel: boolean
  pendingApproval: Approval | null
  pendingBatch: Approval[] | null
  mcpReceipts: Approval[]
  awaitingApproval: boolean
  decide: (decision: BatchDecision[]) => void
  submit: (value: string) => void
  stop: () => void
  startNewConversation: () => void
  onSelectConversation: (id: number) => void
  sidebarOpen: boolean
  setSidebarOpen: (open: boolean) => void
  contextMenu: ConversationMenu | null
  setContextMenu: (menu: ConversationMenu | null) => void
  deleteTarget: number | null
  setDeleteTarget: (id: number | null) => void
  deleteMutation: { mutate: (id: number) => void; reset: () => void; isPending: boolean; error: Error | null }
}

const examplePrompts = [
  '总结我最近导入的文档',
  '我的待办里有什么高优先级事项？',
  '我偏好什么样的回答风格？',
]

export function ChatWorkspace({
  activeId, activeConversation, conversations, conversationsQuery, models, modelsQuery,
  selectedId, chooseModel, turns, messagesQuery, generating, showEmpty, noModel,
  pendingApproval, pendingBatch, mcpReceipts,
  awaitingApproval, decide, submit, stop,
  startNewConversation, onSelectConversation, sidebarOpen, setSidebarOpen,
  contextMenu, setContextMenu, deleteTarget, setDeleteTarget, deleteMutation,
}: Props) {
  const [params] = useSearchParams()
  const sourceId = Number(params.get('conversation')) === activeId ? Number(params.get('message')) : 0
  const sourceVisible = sourceId > 0 && turns.some((turn) => turn.messageId === sourceId)
  useEffect(() => {
    if (!sourceVisible) return
    const frame = requestAnimationFrame(() => document.getElementById(`chat-message-${sourceId}`)?.scrollIntoView?.({ block: 'center' }))
    return () => cancelAnimationFrame(frame)
  }, [sourceId, sourceVisible])

  return (
    <div className="relative flex h-full min-h-0 overflow-hidden">
      {sidebarOpen ? (
        <button
          type="button"
          className="fixed inset-0 z-20 bg-black/50 md:hidden"
          aria-label="关闭会话列表"
          onClick={() => setSidebarOpen(false)}
        />
      ) : null}

      {/* 会话列表（二级侧栏） */}
      <aside
        className={
          'absolute inset-y-0 left-0 z-30 flex w-56 shrink-0 flex-col border-r border-border bg-surface transition-transform md:static md:translate-x-0 ' +
          (sidebarOpen ? 'translate-x-0' : '-translate-x-full md:translate-x-0')
        }
        aria-label="历史会话"
      >
        <div className="border-b border-border p-2">
          <Button
            className="w-full justify-start"
            variant="ghost"
            size="sm"
            onClick={startNewConversation}
            disabled={generating || models.length === 0 || activeId === null}
          >
            <Plus aria-hidden="true" />
            新对话
          </Button>
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
          <div className="px-2 py-1.5 text-[11px] font-medium uppercase tracking-wide text-tertiary">
            最近对话
          </div>
          {conversationsQuery.isPending ? (
            <div className="space-y-1.5 p-1">
              <Skeleton className="h-7 w-full" />
              <Skeleton className="h-7 w-5/6" />
              <Skeleton className="h-7 w-4/6" />
            </div>
          ) : conversationsQuery.isError ? (
            <p className="p-2 text-xs text-danger">{describeError(conversationsQuery.error)}</p>
          ) : conversations.length === 0 ? (
            <p className="p-2 text-xs text-tertiary">还没有历史会话</p>
          ) : (
            <ul className="space-y-px">
              {conversations.map((conv) => (
                <li key={conv.id}>
                  <button
                    type="button"
                    aria-current={conv.id === activeId ? 'true' : undefined}
                    className={
                      'flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px] transition-colors ' +
                      (conv.id === activeId
                        ? 'bg-surface-active font-medium text-primary'
                        : 'text-secondary hover:bg-surface-hover hover:text-primary')
                    }
                    onClick={() => onSelectConversation(conv.id)}
                    onContextMenu={(event) => {
                      event.preventDefault()
                      setContextMenu({
                        id: conv.id,
                        x: Math.min(event.clientX, window.innerWidth - 180),
                        y: Math.min(event.clientY, window.innerHeight - 60),
                      })
                    }}
                    title="右键删除会话"
                  >
                    <MessageSquare className="size-3.5 shrink-0 opacity-70" aria-hidden="true" />
                    <span className="min-w-0 flex-1 truncate">{conv.title || '新会话'}</span>
                    {conv.message_count > 0 ? (
                      <span className="text-[10px] tabular-nums text-tertiary">{conv.message_count}</span>
                    ) : null}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      </aside>

      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-border px-3">
          <Button
            variant="ghost"
            size="icon"
            className="md:hidden"
            aria-label="打开会话列表"
            onClick={() => setSidebarOpen(true)}
          >
            <Menu aria-hidden="true" />
          </Button>
          <div className="min-w-0 flex-1">
            <p className="truncate text-sm font-medium text-primary">
              {activeConversation?.title || (activeId === null ? '新对话' : '对话')}
            </p>
            {pendingApproval ? (
              <p className="truncate text-[11px] text-warning">等待审批，完成后才能继续</p>
            ) : generating ? (
              <p className="truncate text-[11px] text-accent">Lore 正在思考…</p>
            ) : null}
          </div>
          <ModelSelect models={models} value={selectedId} onChange={chooseModel} disabled={generating} />
        </header>

        <div className={showEmpty
          ? 'flex min-h-0 flex-1 flex-col items-center justify-center px-4 pb-16'
          : 'flex min-h-0 flex-1 flex-col'}
        >
          {showEmpty ? (
            <div className="mb-8 w-full max-w-2xl px-4 text-center">
              <div className="mx-auto mb-5 flex size-12 items-center justify-center rounded-xl border border-border bg-surface">
                <Sparkles className="size-5 text-accent" aria-hidden="true" />
              </div>
              <h1 className="text-xl font-semibold tracking-tight text-primary">今天想聊什么？</h1>
              <p className="mt-1.5 text-sm text-secondary">Lore 会检索你的知识库，带着来源回答。</p>
              {noModel ? (
                <div className="mx-auto mt-4 flex max-w-md flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-surface px-4 py-3 text-left">
                  <p className="text-sm text-primary">未配置对话模型</p>
                  <Link to="/settings" className="text-sm font-medium text-accent underline-offset-4 hover:underline">
                    去设置
                  </Link>
                </div>
              ) : (
                <div className="mx-auto mt-6 grid max-w-xl gap-2 sm:grid-cols-3">
                  {examplePrompts.map((prompt) => (
                    <button
                      key={prompt}
                      type="button"
                      className="rounded-lg border border-border bg-surface px-3 py-2.5 text-left text-xs leading-5 text-secondary transition-colors hover:border-border-hover hover:text-primary"
                      onClick={() => submit(prompt)}
                    >
                      {prompt}
                    </button>
                  ))}
                </div>
              )}
            </div>
          ) : (
            <MessageViewport key={activeId ?? 'draft'} streaming={generating || turns.at(-1)?.phase === 'streaming'}>
              <div className="mx-auto w-full max-w-3xl px-5 py-6">
                {modelsQuery.isPending ? (
                  <div role="status" className="py-8">
                    <span className="sr-only">正在加载对话模型</span>
                    <Skeleton className="mx-auto h-5 w-40" />
                  </div>
                ) : modelsQuery.isError ? (
                  <ErrorState
                    title="读取对话模型失败"
                    description={describeError(modelsQuery.error)}
                    onRetry={() => void modelsQuery.refetch()}
                    retrying={modelsQuery.isFetching}
                  />
                ) : noModel ? (
                  <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border bg-surface px-4 py-3">
                    <p className="text-sm text-primary">未配置对话模型</p>
                    <Link to="/settings" className="text-sm font-medium text-accent underline-offset-4 hover:underline">
                      去设置
                    </Link>
                  </div>
                ) : null}

                {activeId !== null && messagesQuery.isError ? (
                  <ErrorState
                    title="读取消息失败"
                    description={describeError(messagesQuery.error)}
                    onRetry={() => void messagesQuery.refetch()}
                    retrying={messagesQuery.isFetching}
                  />
                ) : null}

                {messagesQuery.isPending && activeId !== null ? (
                  <div role="status" className="py-8">
                    <span className="sr-only">正在加载会话</span>
                    <Skeleton className="mx-auto h-5 w-32" />
                  </div>
                ) : null}

                <div className="space-y-8">
                  {turns.map((turn) => (
                    <TurnCard key={turn.id} turn={turn} onStop={stop}>
                      {mcpReceipts.filter((item) => item.user_message_id === turn.messageId).map((item) => (
                        <details key={item.id} className="rounded-md border border-border p-3">
                          <summary className="cursor-pointer text-xs text-secondary">
                            {item.status === 'unknown' ? 'MCP 操作 · 结果未知' : `MCP 操作 · ${item.mcp_target?.tool_name}`}
                          </summary>
                          <MCPApprovalDetails item={item} />
                        </details>
                      ))}
                    </TurnCard>
                  ))}
                </div>
              </div>
            </MessageViewport>
          )}

          <div className={showEmpty ? 'w-full max-w-2xl px-4' : 'shrink-0 px-5 pb-4'}>
            <div className="mx-auto w-full max-w-3xl">
              {pendingBatch ? (
                <ApprovalBatchPanel items={pendingBatch} deciding={generating} onSubmit={decide} />
              ) : (
                <ChatComposer
                  onSubmit={submit}
                  pending={generating}
                  disabled={
                    generating || awaitingApproval ||
                    models.length === 0 || conversationsQuery.isPending ||
                    (activeId !== null && messagesQuery.isPending)
                  }
                />
              )}
            </div>
          </div>
        </div>
      </div>

      {activeId !== null ? <MemoryPanel key={activeId} conversationId={activeId} /> : null}

      {contextMenu ? (
        <div
          className="fixed z-50 w-40 rounded-lg border border-border-hover bg-surface p-1 shadow-xl"
          style={{ left: contextMenu.x, top: contextMenu.y }}
          onMouseDown={(event) => event.stopPropagation()}
        >
          <button
            type="button"
            className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm text-danger transition-colors hover:bg-surface-hover"
            onClick={() => {
              deleteMutation.reset()
              setDeleteTarget(contextMenu.id)
              setContextMenu(null)
            }}
          >
            <Trash2 className="size-4" aria-hidden="true" />
            删除会话
          </button>
        </div>
      ) : null}

      {deleteTarget !== null ? (
        <DeleteConfirmDialog
          title="删除会话"
          targetName={conversations.find((conversation) => conversation.id === deleteTarget)?.title || '新会话'}
          consequence="消息和审批记录会一起删除，无法恢复；已发出的外部操作不会撤销。"
          pending={deleteMutation.isPending}
          onCancel={() => setDeleteTarget(null)}
          onConfirm={() => deleteMutation.mutate(deleteTarget)}
        />
      ) : null}
    </div>
  )
}
