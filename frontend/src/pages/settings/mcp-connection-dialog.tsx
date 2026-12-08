import { useState, type FormEvent } from 'react'

import { describeError } from '@/api/errors'
import type { MCPConfiguration } from '@/api/mcp'
import type { MCPAuthMode, MCPConnection } from '@/api/types'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Modal } from '@/components/ui/modal'

type Props = {
  connection?: MCPConnection
  oauthAvailable: boolean
  working: boolean
  error: Error | null
  onClose: () => void
  onSave: (input: MCPConfiguration) => void
}

export function MCPConnectionDialog({ connection, oauthAvailable, working, error, onClose, onSave }: Props) {
  const [mode, setMode] = useState<MCPAuthMode>(connection?.auth_mode ?? 'bearer')
  const [clearCredential, setClearCredential] = useState(false)
  const [enteringSecret, setEnteringSecret] = useState(false)
  const hasBearer = connection?.auth_mode !== 'oauth' && connection?.has_bearer_token
  const hasClientSecret = connection?.oauth_has_client_secret === true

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

  return (
    <Modal open title={connection ? '编辑 MCP 连接' : '添加 MCP 连接'} onClose={onClose} dismissible={!working} className="max-w-lg">
      <form onSubmit={handleSubmit} className="grid gap-4" aria-busy={working}>
        <fieldset disabled={working} className="grid gap-3">
          <label className="grid gap-1 text-sm">连接名称<Input name="name" data-initial-focus required maxLength={100} defaultValue={connection?.name} /></label>
          <label className="grid gap-1 text-sm">公网 HTTPS MCP 端点<Input name="endpoint" type="url" placeholder="https://example.com/mcp" required defaultValue={connection?.endpoint} /></label>
          {oauthAvailable || connection?.auth_mode === 'oauth' ? (
            <div className="flex flex-wrap items-center gap-2" role="group" aria-label="认证方式">
              <span className="text-sm">认证方式</span>
              <Button type="button" size="sm" variant={mode === 'bearer' ? 'secondary' : 'outline'}
                aria-pressed={mode === 'bearer'} onClick={() => changeMode('bearer')}>Bearer / 无认证</Button>
              <Button type="button" size="sm" variant={mode === 'oauth' ? 'secondary' : 'outline'}
                aria-pressed={mode === 'oauth'} onClick={() => changeMode('oauth')}>OAuth</Button>
            </div>
          ) : null}
          {mode === 'oauth' ? (
            <>
              <label className="grid gap-1 text-sm">客户端 ID<Input name="clientId" required defaultValue={connection?.oauth_client_id} /></label>
              <label className="grid gap-1 text-sm">客户端秘密（可选）
                <Input name="clientSecret" type="password" autoComplete="new-password" disabled={clearCredential}
                  placeholder={hasClientSecret ? '留空保留已保存秘密' : undefined}
                  onChange={(event) => setEnteringSecret(event.target.value !== '')} />
              </label>
              {hasClientSecret ? (
                <label className="flex items-center gap-2 text-sm">
                  <input type="checkbox" checked={clearCredential} onChange={(event) => setClearCredential(event.target.checked)} />
                  清除已有客户端秘密
                </label>
              ) : null}
              <label className="grid gap-1 text-sm">授权服务 Issuer
                <Input name="issuer" type="url" defaultValue={connection?.oauth_issuer}
                  required={!clearCredential && (enteringSecret || hasClientSecret)} />
              </label>
            </>
          ) : (
            <>
              <label className="grid gap-1 text-sm">Bearer 令牌（可选）<Input name="token" type="password" autoComplete="new-password" disabled={clearCredential}
                placeholder={hasBearer ? '留空保留已保存令牌' : undefined} /></label>
              {hasBearer ? (
                <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={clearCredential} onChange={(event) => setClearCredential(event.target.checked)} />清除已有令牌</label>
              ) : null}
            </>
          )}
        </fieldset>
        {error ? <Alert>{describeError(error)}</Alert> : null}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" disabled={working} onClick={onClose}>取消</Button>
          <Button type="submit" disabled={working}>{working ? '保存中…' : '保存连接'}</Button>
        </div>
      </form>
    </Modal>
  )
}
