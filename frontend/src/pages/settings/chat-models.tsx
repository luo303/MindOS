import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2, PlugZap, Plus, Star, Trash2 } from 'lucide-react'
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
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { EmptyState } from '@/components/empty-state'
import { Skeleton } from '@/components/ui/skeleton'
import { useToast } from '@/lib/toast'

import { ChatModelDialog } from './chat-model-dialog'

export function ChatModelsCard() {
  const queryClient = useQueryClient()
  const notify = useToast()
  const modelsQuery = useQuery({
    queryKey: chatModelKeys.all,
    queryFn: ({ signal }) => fetchChatModels(signal),
  })
  const models = modelsQuery.data ?? []

  const [editing, setEditing] = useState<ChatModel | 'new' | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<ChatModel | null>(null)

  const invalidate = () => queryClient.invalidateQueries({ queryKey: chatModelKeys.all })

  const deleteMutation = useMutation({
    mutationFn: deleteChatModel,
    onSuccess: () => {
      setDeleteTarget(null)
      void invalidate()
    },
  })
  const defaultMutation = useMutation({ mutationFn: setDefaultChatModel })
  const testMutation = useMutation({ mutationFn: (id: number) => testChatModel(id) })

  return (
    <section aria-labelledby="chat-models-heading" className="glass-surface space-y-4 p-4 sm:p-6">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="chat-models-heading" className="font-semibold">对话模型</h2>
        <Button variant="secondary" size="sm" onClick={() => setEditing('new')}>
          <Plus aria-hidden="true" />
          添加模型
        </Button>
      </header>
      <div className="space-y-4">
        {modelsQuery.isPending ? (
          <div className="space-y-2">
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
          </div>
        ) : modelsQuery.error ? (
          <Alert title="读取对话模型失败">
            <p>{describeError(modelsQuery.error)}</p>
            <Button variant="outline" size="sm" className="mt-2" disabled={modelsQuery.isFetching} onClick={() => void modelsQuery.refetch()}>
              重试读取模型
            </Button>
          </Alert>
        ) : models.length === 0 ? (
          <EmptyState title="未配置对话模型" />
        ) : (
          <ul className="divide-y">
            {models.map((model) => (
              <li key={model.id} className="flex flex-wrap items-start justify-between gap-2 py-3 first:pt-0">
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-sm font-medium">{model.name}</span>
                    {model.is_default ? (
                      <Badge variant="outline" className="gap-1">
                        <Star className="size-3" aria-hidden="true" />
                        默认
                      </Badge>
                    ) : null}
                    {model.api_key_configured ? (
                      <Badge variant="outline">Key ****{model.api_key_hint || '（短）'}</Badge>
                    ) : (
                      <Badge variant="outline">未填 Key</Badge>
                    )}
                  </div>
                  <p className="text-muted-foreground text-xs break-all">
                    {model.model} · {model.base_url}
                  </p>
                </div>
                <div className="flex flex-wrap items-center gap-1">
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      testMutation.mutate(model.id, {
                        onSuccess: (result) => notify(`「${model.name}」连通 · ${result.model} · ${result.latency_ms} ms`),
                        onError: (error) => notify(`「${model.name}」测试失败：${describeError(error)}`, 'error'),
                      })
                    }}
                    disabled={testMutation.isPending}
                  >
                    {testMutation.isPending && testMutation.variables === model.id ? (
                      <Loader2 className="animate-spin" aria-hidden="true" />
                    ) : (
                      <PlugZap aria-hidden="true" />
                    )}
                    测试
                  </Button>
                  {model.is_default ? null : (
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => defaultMutation.mutate(model.id, {
                        onSuccess: () => {
                          notify(`已将「${model.name}」设为默认模型`)
                          void invalidate()
                        },
                        onError: (error) => notify(`设置默认模型失败：${describeError(error)}`, 'error'),
                      })}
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
                    size="sm"
                    onClick={() => {
                      deleteMutation.reset()
                      setDeleteTarget(model)
                    }}
                    aria-label={`删除 ${model.name}`}
                  >
                    <Trash2 aria-hidden="true" />
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        )}

        {deleteTarget ? (
          <DeleteConfirmDialog
            title="删除对话模型"
            targetName={deleteTarget.name}
            pending={deleteMutation.isPending}
            error={deleteMutation.error}
            onCancel={() => setDeleteTarget(null)}
            onConfirm={() => deleteMutation.mutate(deleteTarget.id)}
          />
        ) : null}

        {editing ? (
          <ChatModelDialog
            key={editing === 'new' ? 'new' : editing.id}
            model={editing === 'new' ? null : editing}
            isFirstModel={models.length === 0}
            onClose={() => setEditing(null)}
          />
        ) : null}
      </div>
    </section>
  )
}
