import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CheckCircle2, Loader2, XCircle } from 'lucide-react'
import { useState, type FormEvent, type ReactNode } from 'react'

import { chatModelKeys, createChatModel, updateChatModel } from '@/api/chat-models'
import { describeError } from '@/api/errors'
import type { ChatModel, ChatModelInput } from '@/api/types'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Modal } from '@/components/ui/modal'
import { useToast } from '@/lib/toast'

type Draft = {
  name: string
  base_url: string
  model: string
  api_key: string
  temperature: string
  context_window: string
  max_tokens: string
}

const emptyDraft: Draft = {
  name: '',
  base_url: '',
  model: '',
  api_key: '',
  temperature: '',
  context_window: '',
  max_tokens: '',
}

export function ChatModelDialog({
  model,
  isFirstModel,
  onClose,
}: {
  model: ChatModel | null
  isFirstModel: boolean
  onClose: () => void
}) {
  const queryClient = useQueryClient()
  const notify = useToast()
  // 密钥提示不会回填到密码框。
  const [draft, setDraft] = useState<Draft>(() => model ? {
    ...emptyDraft,
    name: model.name,
    base_url: model.base_url,
    model: model.model,
    temperature: model.temperature === null ? '' : String(model.temperature),
    context_window: model.context_window === null ? '' : String(model.context_window),
    max_tokens: model.max_tokens === null ? '' : String(model.max_tokens),
  } : emptyDraft)
  const [clearKey, setClearKey] = useState(false)
  const saveMutation = useMutation({
    mutationFn: (input: ChatModelInput) => model
      ? updateChatModel(model.id, input)
      : createChatModel(input),
  })
  const saving = saveMutation.isPending

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (saving) return

    const apiKey = draft.api_key.trim()
    const input: ChatModelInput = {
      name: draft.name.trim(),
      base_url: draft.base_url.trim(),
      model: draft.model.trim(),
      temperature: draft.temperature.trim() === '' ? null : Number(draft.temperature),
      context_window: draft.context_window === '' ? null : Number(draft.context_window),
      max_tokens: draft.max_tokens.trim() === '' ? null : Number(draft.max_tokens),
      ...(clearKey || apiKey !== '' ? { api_key: clearKey ? '' : apiKey } : {}),
    }
    saveMutation.mutate(model ? input : { ...input, is_default: isFirstModel }, {
      onSuccess: () => {
        onClose()
        notify(model ? '对话模型已更新' : '对话模型已添加')
        void queryClient.invalidateQueries({ queryKey: chatModelKeys.all })
      },
    })
  }

  return (
    <Modal
      open
      title={model ? `编辑：${model.name}` : '新增对话模型'}
      onClose={onClose}
      dismissible={!saving}
      className="max-w-xl"
    >
      <form onSubmit={handleSubmit} className="space-y-4" aria-busy={saving}>
        <fieldset className="grid min-w-0 gap-3 sm:grid-cols-2" disabled={saving}>
          <Field label="名称（唯一）">
            <Input
              data-initial-focus
              value={draft.name}
              onChange={(event) => setDraft({ ...draft, name: event.target.value })}
              placeholder="例如：讯飞 Spark"
              required
              maxLength={64}
            />
          </Field>
          <Field label="模型 ID">
            <Input
              value={draft.model}
              onChange={(event) => setDraft({ ...draft, model: event.target.value })}
              placeholder="spark-x2.6"
              required
              maxLength={128}
            />
          </Field>
          <Field label="Base URL（不含 /chat/completions）" className="sm:col-span-2">
            <Input
              value={draft.base_url}
              onChange={(event) => setDraft({ ...draft, base_url: event.target.value })}
              placeholder="https://maas-api.cn-huabei-1.xf-yun.com/v2"
              required
            />
          </Field>
          <Field label="API Key">
            <Input
              type="password"
              value={draft.api_key}
              onChange={(event) => setDraft({ ...draft, api_key: event.target.value })}
              placeholder={model ? '留空表示不修改' : '该端点不需要就留空'}
              disabled={clearKey}
              autoComplete="off"
            />
          </Field>
          {model ? (
            <label className="flex items-center gap-2 self-end py-2 text-xs">
              <input
                type="checkbox"
                checked={clearKey}
                onChange={(event) => setClearKey(event.target.checked)}
              />
              清除已保存的 Key
            </label>
          ) : null}
          <Field label="temperature（可空）">
            <Input
              value={draft.temperature}
              onChange={(event) => setDraft({ ...draft, temperature: event.target.value })}
              placeholder="0 ~ 2，留空用厂商默认"
              inputMode="decimal"
            />
          </Field>
          <Field label="上下文窗口（token）">
            <Input
              type="number"
              min={1}
              max={2147483647}
              value={draft.context_window}
              onChange={(event) => setDraft({ ...draft, context_window: event.target.value })}
              placeholder="留空用部署默认"
            />
          </Field>
          <Field label="max_tokens（可空）">
            <Input
              value={draft.max_tokens}
              onChange={(event) => setDraft({ ...draft, max_tokens: event.target.value })}
              placeholder="留空用厂商默认"
              inputMode="numeric"
            />
          </Field>
        </fieldset>
        {saveMutation.error ? (
          <Alert>{describeError(saveMutation.error)}</Alert>
        ) : null}
        <div className="flex items-center justify-end gap-2 border-t pt-3">
          <Button type="button" variant="ghost" size="sm" onClick={onClose} disabled={saving}>
            <XCircle aria-hidden="true" />
            取消
          </Button>
          <Button type="submit" size="sm" disabled={saving}>
            {saving ? <Loader2 className="animate-spin" aria-hidden="true" /> : <CheckCircle2 aria-hidden="true" />}
            {saving ? '保存中' : '保存'}
          </Button>
        </div>
      </form>
    </Modal>
  )
}

function Field({
  label,
  children,
  className,
}: {
  label: string
  children: ReactNode
  className?: string
}) {
  return (
    <label className={`space-y-1 ${className ?? ''}`}>
      <span className="text-muted-foreground block text-xs">{label}</span>
      {children}
    </label>
  )
}
