import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Bot, PlugZap, Star, Trash2 } from 'lucide-react'
import { useState } from 'react'

import {
  chatModelKeys,
  deleteChatModel,
  fetchChatModels,
  setDefaultChatModel,
  testChatModel,
} from '@/api/chat-models'
import { describeError } from '@/api/errors'
import type { ChatModel } from '@/api/types'
import { DeleteConfirmDialog } from '@/components/delete-confirm-dialog'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useToast } from '@/lib/toast'

import { ChatModelDialog } from './chat-model-dialog'
import { SettingsPanel, SettingsRow } from './settings-layout'

/** 读取失败：保留「读取对话模型失败」这个名称，错误码和请求编号不进文案。 */
function LoadError({ message, onRetry, retrying }: { message: string; onRetry: () => void; retrying: boolean }) {
  return (
    <div role="alert" className="flex flex-wrap items-center justify-between gap-3 px-4 py-5">
      <div className="min-w-0">
        <p className="text-[13px] font-medium text-primary">读取对话模型失败</p>
        <p className="mt-0.5 text-xs break-words text-tertiary">{message}</p>
      </div>
      <Button variant="outline" size="sm" onClick={onRetry} disabled={retrying}>重试读取模型</Button>
    </div>
  )
}

function PanelSkeleton() {
  return (
    <div className="space-y-3 p-4" role="status">
      <p className="sr-only">正在加载</p>
      {[0, 1].map((index) => (
        <div key={index} className="flex items-center gap-3">
          <Skeleton className="size-8 rounded-lg" />
          <div className="flex-1 space-y-1.5">
            <Skeleton className="h-3.5 w-32" />
            <Skeleton className="h-3 w-52" />
          </div>
          <Skeleton className="h-3.5 w-24" />
        </div>
      ))}
    </div>
  )
}

/**
 * 对话模型列表。「添加模型」由设置页放在区块标题上（见 dialogOpen）。
 */
export function ChatModelsCard({
  dialogOpen,
  onDialogOpenChange,
}: {
  /** 「添加模型」按钮在区块标题上，由设置页持有开关。加载态与失败态不打开它，避免还不知道已有几个模型时允许新增。 */
  dialogOpen: boolean
  onDialogOpenChange: (open: boolean) => void
}) {
  const queryClient = useQueryClient()
  const notify = useToast()
  const modelsQuery = useQuery({
    queryKey: chatModelKeys.all,
    queryFn: ({ signal }) => fetchChatModels(signal),
  })
  const models = modelsQuery.data ?? []

  const [editing, setEditing] = useState<ChatModel | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<ChatModel | null>(null)

  const invalidate = () => queryClient.invalidateQueries({ queryKey: chatModelKeys.all })

  const deleteMutation = useMutation({
    mutationFn: deleteChatModel,
    onSuccess: () => {
      setDeleteTarget(null)
      notify('对话模型已删除')
      void invalidate()
    },
    onError: (error) => notify(`删除对话模型失败：${describeError(error)}`, 'error'),
  })
  const defaultMutation = useMutation({ mutationFn: setDefaultChatModel })
  const testMutation = useMutation({ mutationFn: (id: number) => testChatModel(id) })

  if (modelsQuery.isPending) {
    return (
      <SettingsPanel aria-busy>
        <PanelSkeleton />
      </SettingsPanel>
    )
  }
  if (modelsQuery.error) {
    return (
      <SettingsPanel>
        <LoadError message={describeError(modelsQuery.error)} onRetry={() => void modelsQuery.refetch()} retrying={modelsQuery.isFetching} />
      </SettingsPanel>
    )
  }

  return (
    <SettingsPanel>
      {models.length === 0 ? (
        <p className="px-4 py-6 text-xs leading-5 text-tertiary">还没有对话模型。添加一个 OpenAI 兼容端点后，Lore 才能回答问题。</p>
      ) : (
        <ul className="divide-y divide-border">
          {models.map((model) => {
            const testing = testMutation.isPending && testMutation.variables === model.id
            return (
              <li key={model.id}>
                <SettingsRow
                  icon={<Bot size={15} />}
                  title={
                    <span className="inline-flex items-center gap-2">
                      {model.name}
                      {model.is_default ? (
                        <span className="inline-flex items-center gap-1 rounded-full bg-accent/10 px-1.5 py-px text-[10px] font-medium text-accent">
                          <Star className="size-2.5" aria-hidden="true" />
                          默认
                        </span>
                      ) : null}
                      <span className={model.api_key_configured ? 'text-tertiary' : 'text-warning'}>
                        {model.api_key_configured ? `Key ****${model.api_key_hint || '（短）'}` : '未填 Key'}
                      </span>
                    </span>
                  }
                  subtitle={`${model.model} · ${model.base_url}`}
                  trailing={
                    <>
                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() =>
                          testMutation.mutate(model.id, {
                            onSuccess: (result) => notify(`「${model.name}」连通 · ${result.model} · ${result.latency_ms} ms`),
                            onError: (error) => notify(`「${model.name}」测试失败：${describeError(error)}`, 'error'),
                          })
                        }
                        disabled={testMutation.isPending}
                      >
                        <PlugZap className={testing ? 'spinner' : ''} aria-hidden="true" />
                        {testing ? '测试中' : '测试'}
                      </Button>
                      {model.is_default ? null : (
                        <Button
                          variant="ghost"
                          size="sm"
                          onClick={() =>
                            defaultMutation.mutate(model.id, {
                              onSuccess: () => {
                                notify(`已将「${model.name}」设为默认模型`)
                                void invalidate()
                              },
                              onError: (error) => notify(`设置默认模型失败：${describeError(error)}`, 'error'),
                            })
                          }
                          disabled={defaultMutation.isPending}
                        >
                          设为默认
                        </Button>
                      )}
                      <Button variant="ghost" size="sm" onClick={() => setEditing(model)}>
                        编辑
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        className="text-tertiary hover:text-danger"
                        onClick={() => {
                          deleteMutation.reset()
                          setDeleteTarget(model)
                        }}
                        aria-label={`删除 ${model.name}`}
                      >
                        <Trash2 aria-hidden="true" />
                      </Button>
                    </>
                  }
                />
              </li>
            )
          })}
        </ul>
      )}

      {deleteTarget ? (
        <DeleteConfirmDialog
          title="删除对话模型"
          targetName={deleteTarget.name}
          pending={deleteMutation.isPending}
          onCancel={() => setDeleteTarget(null)}
          onConfirm={() => deleteMutation.mutate(deleteTarget.id)}
        />
      ) : null}

      {dialogOpen ? (
        <ChatModelDialog
          model={null}
          isFirstModel={models.length === 0}
          onClose={() => onDialogOpenChange(false)}
        />
      ) : null}

      {editing ? (
        <ChatModelDialog
          key={editing.id}
          model={editing}
          isFirstModel={false}
          onClose={() => setEditing(null)}
        />
      ) : null}
    </SettingsPanel>
  )
}
