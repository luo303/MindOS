import { Loader2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'

import type { MCPConfiguration } from '@/api/mcp'
import type { MCPAuthMode, MCPConnection } from '@/api/types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Modal } from '@/components/ui/modal'
import { cn } from '@/lib/utils'

import { CheckboxRow, FormField } from './form-controls'

type Props = {
  connection?: MCPConnection
  oauthAvailable: boolean
  working: boolean
  onClose: () => void
  onSave: (input: MCPConfiguration | { name: string }) => void
}

const authChoices: ReadonlyArray<{ value: MCPAuthMode; label: string; hint: string }> = [
  { value: 'bearer', label: 'Bearer / 无认证', hint: '请求头携带固定令牌，适合自建或内网服务。' },
  { value: 'oauth', label: 'OAuth', hint: '跳转到授权服务登录，适合支持 OAuth 的公网服务。' },
]

export function MCPConnectionDialog({ connection, oauthAvailable, working, onClose, onSave }: Props) {
  const isProvider = connection?.provider !== undefined && connection.provider !== null
  const [mode, setMode] = useState<MCPAuthMode>(connection?.auth_mode ?? 'bearer')
  const [clearCredential, setClearCredential] = useState(false)
  const [enteringSecret, setEnteringSecret] = useState(false)
  const hasBearer = connection?.auth_mode !== 'oauth' && connection?.has_bearer_token
  const hasClientSecret = connection?.oauth_has_client_secret === true
  const canChooseAuth = oauthAvailable || connection?.auth_mode === 'oauth'

  function changeMode(next: MCPAuthMode) {
    if (next === mode) return
    setMode(next)
    setClearCredential(false)
    setEnteringSecret(false)
  }

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (working) return
    const fields = new FormData(event.currentTarget)
    const name = String(fields.get('name') ?? '').trim()
    const endpoint = String(fields.get('endpoint') ?? '').trim()
    if (isProvider) {
      onSave({ name })
      return
    }
    if (mode === 'oauth') {
      const clientId = String(fields.get('clientId') ?? '').trim()
      const secret = String(fields.get('clientSecret') ?? '')
      const issuer = String(fields.get('issuer') ?? '').trim()
      onSave({ name, endpoint, auth_mode: 'oauth', oauth_client_id: clientId,
        ...(clearCredential || secret ? { oauth_client_secret: clearCredential ? '' : secret } : {}),
        ...(issuer || connection?.oauth_issuer ? { oauth_issuer: issuer } : {}),
      })
      return
    }
    const token = String(fields.get('token') ?? '').trim()
    onSave({ name, endpoint,
      ...(connection?.auth_mode === 'oauth' ? { auth_mode: 'bearer' } : {}),
      ...(clearCredential || token ? { bearer_token: clearCredential ? '' : token } : {}),
    })
  }

  const currentHint = authChoices.find((choice) => choice.value === mode)?.hint

  return (
    <Modal open title={connection ? '编辑 MCP 连接' : '添加 MCP 连接'} onClose={onClose} dismissible={!working} className="max-w-lg">
      <form onSubmit={handleSubmit} className="space-y-6" aria-busy={working}>
        <fieldset disabled={working} className="space-y-4">
          <FormField label="连接名称">
            {(id) => <Input id={id} name="name" data-initial-focus required maxLength={100} defaultValue={connection?.name} placeholder="例如：团队文档库" />}
          </FormField>
          {isProvider ? (
            <div>
              <p className="text-xs font-medium text-primary">MCP 端点</p>
              <p className="mt-1 text-xs break-all text-tertiary">{connection?.endpoint}</p>
            </div>
          ) : (
            <FormField label="公网 HTTPS MCP 端点" hint="只接受公网 HTTPS 地址，不能指向内网。">
              {(id) => <Input id={id} name="endpoint" type="url" placeholder="https://example.com/mcp" required defaultValue={connection?.endpoint} />}
            </FormField>
          )}
        </fieldset>

        {isProvider ? null : canChooseAuth ? (
          <div className="space-y-2">
            <p className="text-xs font-medium text-primary">认证方式</p>
            <div role="group" aria-label="认证方式" className="inline-flex rounded-lg border border-border bg-surface-hover p-0.5">
              {authChoices.map((choice) => {
                const active = mode === choice.value
                return (
                  <button
                    key={choice.value}
                    type="button"
                    aria-pressed={active}
                    disabled={working}
                    onClick={() => changeMode(choice.value)}
                    className={cn(
                      'rounded-md px-3 py-1.5 text-xs font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50',
                      active ? 'bg-surface text-primary shadow-sm' : 'text-secondary hover:text-primary',
                    )}
                  >
                    {choice.label}
                  </button>
                )
              })}
            </div>
            <p className="text-[11px] leading-4 text-tertiary">{currentHint}</p>
          </div>
        ) : null}

        {isProvider ? null : (
        <fieldset disabled={working} className="space-y-4">
          {mode === 'oauth' ? (
            <>
              <FormField label="客户端 ID">
                {(id) => <Input id={id} name="clientId" required defaultValue={connection?.oauth_client_id} />}
              </FormField>
              <FormField
                label="客户端秘密（可选）"
                hint={hasClientSecret ? '已保存一个秘密。留空保留，勾选下方选项可清除。' : '公开客户端可以不填。'}
              >
                {(id) => (
                  <div className="space-y-2">
                    <Input id={id} name="clientSecret" type="password" autoComplete="new-password" disabled={clearCredential}
                      onChange={(event) => setEnteringSecret(event.target.value !== '')} />
                    {hasClientSecret ? (
                      <CheckboxRow label="清除已有客户端秘密" checked={clearCredential} onChange={(event) => setClearCredential(event.target.checked)} />
                    ) : null}
                  </div>
                )}
              </FormField>
              <FormField label="授权服务 Issuer" hint="填写了客户端秘密时必须提供。">
                {(id) => (
                  <Input id={id} name="issuer" type="url" defaultValue={connection?.oauth_issuer}
                    required={!clearCredential && (enteringSecret || hasClientSecret)} />
                )}
              </FormField>
            </>
          ) : (
            <FormField label="Bearer 令牌（可选）" hint={hasBearer ? '已保存一个令牌。留空保留，勾选下方选项可清除。' : '端点不需要认证时留空。'}>
              {(id) => (
                <div className="space-y-2">
                  <Input id={id} name="token" type="password" autoComplete="new-password" disabled={clearCredential} />
                  {hasBearer ? (
                    <CheckboxRow label="清除已有令牌" checked={clearCredential} onChange={(event) => setClearCredential(event.target.checked)} />
                  ) : null}
                </div>
              )}
            </FormField>
          )}
        </fieldset>
        )}

        <div className="flex items-center justify-end gap-2 border-t border-border pt-4">
          <Button type="button" variant="ghost" size="sm" disabled={working} onClick={onClose}>取消</Button>
          <Button type="submit" size="sm" disabled={working}>
            {working ? <Loader2 className="animate-spin" aria-hidden="true" /> : null}
            {working ? '保存中…' : '保存连接'}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
