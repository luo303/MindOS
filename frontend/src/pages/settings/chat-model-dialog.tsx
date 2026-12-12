import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { useState, type FormEvent, type ReactNode } from 'react'

import { chatModelKeys, createChatModel, updateChatModel } from '@/api/chat-models'
import { describeError } from '@/api/errors'
import type { ChatModel, ChatModelInput } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Modal } from '@/components/ui/modal'
import { useToast } from '@/lib/toast'

import { CheckboxRow, FormField } from './form-controls'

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

function initialDraft(model: ChatModel | null): Draft {
  if (!model) {
    return emptyDraft
  }
  return {
    ...emptyDraft,
    name: model.name,
    base_url: model.base_url,
    model: model.model,
    temperature: model.temperature === null ? '' : String(model.temperature),
    context_window: model.context_window === null ? '' : String(model.context_window),
    max_tokens: model.max_tokens === null ? '' : String(model.max_tokens),
  }
}

/** 弹框里的一个分组：小标题 + 若干字段。标题贴近自己的字段，组与组之间留更大间距。 */
function FormGroup({ title, description, children }: { title: string; description?: string; children: ReactNode }) {
  return (
    <fieldset className="space-y-4">
      <legend className="mb-2 text-[11px] font-medium uppercase tracking-wide text-tertiary">{title}</legend>
      {description ? <p className="-mt-1 mb-3 text-xs leading-5 text-tertiary">{description}</p> : null}
      {children}
    </fieldset>
  )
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
  const [draft, setDraft] = useState<Draft>(() => initialDraft(model))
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
      onError: (error) => notify(`保存对话模型失败：${describeError(error)}`, 'error'),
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
      <form onSubmit={handleSubmit} className="space-y-6" aria-busy={saving}>
        <FormGroup title="基本信息">
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField label="名称（唯一）">
              {(id) => (
                <Input
                  id={id}
                  data-initial-focus
                  value={draft.name}
                  onChange={(event) => setDraft({ ...draft, name: event.target.value })}
                  placeholder="例如：讯飞 Spark"
                  required
                  maxLength={64}
                />
              )}
            </FormField>
            <FormField label="模型 ID">
              {(id) => (
                <Input
                  id={id}
                  value={draft.model}
                  onChange={(event) => setDraft({ ...draft, model: event.target.value })}
                  placeholder="spark-x2.6"
                  required
                  maxLength={128}
                />
              )}
            </FormField>
          </div>
          <FormField label="Base URL" hint="OpenAI 兼容端点，不含 /chat/completions。">
            {(id) => (
              <Input
                id={id}
                value={draft.base_url}
                onChange={(event) => setDraft({ ...draft, base_url: event.target.value })}
                placeholder="https://maas-api.cn-huabei-1.xf-yun.com/v2"
                required
              />
            )}
          </FormField>
          <FormField label="API Key" hint={model ? '留空表示不修改。' : '该端点不需要就留空。'}>
            {(id) => (
              <div className="space-y-2">
                <Input
                  id={id}
                  type="password"
                  value={draft.api_key}
                  onChange={(event) => setDraft({ ...draft, api_key: event.target.value })}
                  placeholder={model ? `已保存，末四位 ${model.api_key_hint || '—'}` : 'sk-…'}
                  disabled={clearKey}
                  autoComplete="off"
                />
                {model ? (
                  <CheckboxRow
                    label="清除已保存的 Key"
                    checked={clearKey}
                    onChange={(event) => setClearKey(event.target.checked)}
                  />
                ) : null}
              </div>
            )}
          </FormField>
        </FormGroup>

        <FormGroup title="生成参数" description="留空使用厂商或部署的默认值。">
          <div className="grid gap-4 sm:grid-cols-3">
            <FormField label="temperature" optional>
              {(id) => (
                <Input
                  id={id}
                  value={draft.temperature}
                  onChange={(event) => setDraft({ ...draft, temperature: event.target.value })}
                  placeholder="0 ~ 2"
                  inputMode="decimal"
                />
              )}
            </FormField>
            <FormField label="上下文窗口" optional>
              {(id) => (
                <Input
                  id={id}
                  type="number"
                  min={1}
                  max={2147483647}
                  value={draft.context_window}
                  onChange={(event) => setDraft({ ...draft, context_window: event.target.value })}
                  placeholder="token 数"
                />
              )}
            </FormField>
            <FormField label="max_tokens" optional>
              {(id) => (
                <Input
                  id={id}
                  value={draft.max_tokens}
                  onChange={(event) => setDraft({ ...draft, max_tokens: event.target.value })}
                  placeholder="token 数"
                  inputMode="numeric"
                />
              )}
            </FormField>
          </div>
        </FormGroup>

        <div className="flex items-center justify-end gap-2 border-t border-border pt-4">
          <Button type="button" variant="ghost" size="sm" onClick={onClose} disabled={saving}>
            取消
          </Button>
          <Button type="submit" size="sm" disabled={saving}>
            {saving ? <Loader2 className="animate-spin" aria-hidden="true" /> : null}
            {saving ? '保存中' : model ? '保存修改' : '添加模型'}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
