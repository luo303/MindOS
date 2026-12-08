import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { useState } from 'react'
import { useSearchParams } from 'react-router'

import { describeError } from '@/api/errors'
import {
  deleteMCPConnection, fetchMCPConnections, mcpKeys, refreshMCPConnection, revokeMCPOAuth,
  saveMCPConnection, setMCPPolicy, startMCPOAuth,
} from '@/api/mcp'
import type { MCPConnection, MCPPolicy } from '@/api/types'
import { DeleteConfirmDialog } from '@/components/delete-confirm-dialog'
import { StatusPill } from '@/components/status-pill'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Modal } from '@/components/ui/modal'
import { useToast } from '@/lib/toast'
import { useAuthorization } from '@/lib/use-authorization'

import { MCPConnectionDialog } from './mcp-connection-dialog'

type MutationAction = () => Promise<unknown>
type Dialog =
  | { mode: 'add' }
  | { mode: 'edit' | 'delete' | 'revoke'; connection: MCPConnection }
  | { mode: 'trust'; connection: MCPConnection; tool: MCPConnection['tools'][number] }

export function MCPConnectionsCard() {
  const query = useQuery({ queryKey: mcpKeys.all, queryFn: ({ signal }) => fetchMCPConnections(signal) })
  const queryClient = useQueryClient()
  const notify = useToast()
  const [params, setParams] = useSearchParams()
  const callback = params.get('mcp_oauth')
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const authorization = useAuthorization(startMCPOAuth)
  const mutation = useMutation({
    mutationFn: (action: MutationAction) => action(),
    gcTime: 0,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: mcpKeys.all }),
  })
  const working = mutation.isPending || authorization.isPending
  const oauthAvailable = query.data?.oauth_available === true

  function clearCallback() {
    if (callback !== 'failed' && callback !== 'authorized') return
    const next = new URLSearchParams(params)
    next.delete('mcp_oauth')
    setParams(next, { replace: true })
  }

  function openDialog(next: Dialog) {
    authorization.reset()
    mutation.reset()
    setDialog(next)
  }

  function handleAction(action: MutationAction, message: string, closeDialog = false) {
    authorization.reset()
    mutation.mutate(action, {
      onSuccess: () => {
        if (closeDialog) {
          mutation.reset()
          setDialog(null)
        }
        notify(message)
      },
    })
  }

  function authorize(id: number) {
    clearCallback()
    mutation.reset()
    authorization.start(id)
  }

  return (
    <section aria-labelledby="mcp-heading" className="glass-surface flex flex-col gap-4 p-4 sm:p-6">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="mcp-heading" className="font-semibold">MCP 连接</h2>
        {query.data?.enabled ? (
          <Button size="sm" variant="secondary" disabled={working} onClick={() => openDialog({ mode: 'add' })}>
            <Plus aria-hidden="true" /> 添加连接
          </Button>
        ) : null}
      </header>
      {callback === 'failed' ? <Alert>MCP 授权失败，请重试。</Alert> : null}
      {callback === 'authorized' ? <p className="text-sm" role="status">MCP 授权成功</p> : null}
      {query.isPending ? <p role="status" className="text-muted-foreground text-sm">读取中…</p> : null}
      {query.isError ? <Alert>{describeError(query.error)} <Button size="sm" variant="ghost" disabled={query.isFetching} onClick={() => void query.refetch()}>重试</Button></Alert> : null}
      {query.data?.enabled === false ? <p className="text-muted-foreground text-sm">此部署未启用 MCP</p> : null}
      {!dialog && mutation.error ? <Alert>{describeError(mutation.error)}</Alert> : null}
      {authorization.error ? <Alert>{describeError(authorization.error)}</Alert> : null}
      {query.data?.items.length ? (
        <div className="divide-y border-y">
          {query.data.items.map((connection) => {
            const oauth = connection.auth_mode === 'oauth'
            const authorized = connection.oauth_status === 'authorized'
            const ready = !oauth || authorized
            return (
              <article key={connection.id} className="min-w-0 space-y-2 py-3">
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <h3 className="min-w-0 font-medium wrap-anywhere">{connection.name}</h3>
                      {oauth ? <StatusPill tone={authorized ? 'ok' : 'warn'}>{authorized ? '已授权' : '待授权'}</StatusPill> : null}
                    </div>
                    <p className="text-muted-foreground text-xs wrap-anywhere">{connection.endpoint}</p>
                    {oauth && connection.oauth_issuer ? (
                      <dl className="text-muted-foreground flex flex-wrap gap-x-2 text-xs">
                        <dt>授权服务 Issuer</dt>
                        <dd className="min-w-0 wrap-anywhere">{connection.oauth_issuer}</dd>
                      </dl>
                    ) : null}
                  </div>
                  <div className="flex flex-wrap items-center gap-x-1 gap-y-2">
                    {oauth && oauthAvailable ? (
                      <Button size="sm" variant="outline" disabled={working} onClick={() => authorize(connection.id)}>
                        {authorization.isPending && authorization.variables === connection.id ? '正在打开授权页面…' : authorized ? '重新授权' : '授权'}
                      </Button>
                    ) : null}
                    {ready ? (
                      <Button size="sm" variant="outline" disabled={working} onClick={() => handleAction(() => refreshMCPConnection(connection.id), 'MCP 工具目录已刷新')}>
                        测试并刷新
                      </Button>
                    ) : null}
                    {oauth && authorized ? (
                      <Button size="sm" variant="ghost" disabled={working} onClick={() => openDialog({ mode: 'revoke', connection })}>解除授权</Button>
                    ) : null}
                    <Button size="sm" variant="ghost" disabled={working} onClick={() => openDialog({ mode: 'edit', connection })}>编辑</Button>
                    <Button size="sm" variant="ghost" disabled={working} onClick={() => openDialog({ mode: 'delete', connection })}>删除</Button>
                    {ready ? (
                      <label className="flex min-h-9 cursor-pointer items-center gap-1.5 px-2 text-sm has-disabled:cursor-default has-disabled:opacity-50"
                        title="Lore 可在对话中向此服务发送已授权的工具参数">
                        <input type="checkbox" className="size-4 accent-primary" aria-label={`启用 ${connection.name}`} checked={connection.enabled} disabled={working}
                          onChange={(event) => {
                            const enabled = event.target.checked
                            handleAction(() => saveMCPConnection({ enabled }, connection.id), enabled ? 'MCP 连接已启用' : 'MCP 连接已停用')
                          }} />
                        用于对话
                      </label>
                    ) : null}
                  </div>
                </div>
                {ready && connection.tools.length > 0 ? (
                  <ul aria-label={`${connection.name}的工具`} className="divide-y rounded-lg border px-3">
                    {connection.tools.map((tool) => (
                      <li key={tool.id} className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-3 py-2">
                        {tool.description ? (
                          <details className="pt-1.5 text-sm wrap-anywhere">
                            <summary className="cursor-pointer font-medium">{tool.name}</summary>
                            <p className="text-muted-foreground mt-1 text-xs">{tool.description}</p>
                          </details>
                        ) : <p className="pt-1.5 text-sm font-medium wrap-anywhere">{tool.name}</p>}
                        {tool.unsupported_reason ? (
                          <span className="text-muted-foreground py-1.5 text-xs">参数格式不受支持</span>
                        ) : (
                          <select aria-label={`${tool.name} 的授权方式`} value={tool.policy} disabled={working}
                            className="bg-background min-h-8 rounded-md border px-2 text-sm disabled:opacity-50"
                            onChange={(event) => {
                              const policy = event.target.value as MCPPolicy
                              if (policy === 'trusted_read') {
                                openDialog({ mode: 'trust', connection, tool })
                                return
                              }
                              handleAction(() => setMCPPolicy(connection.id, tool, policy), '工具授权已更新')
                            }}>
                            <option value="disabled">禁用</option>
                            <option value="approval_required">每次审批</option>
                            {tool.trusted_read_allowed ? <option value="trusted_read">信任为只读</option> : null}
                          </select>
                        )}
                      </li>
                    ))}
                  </ul>
                ) : null}
              </article>
            )
          })}
        </div>
      ) : null}
      {dialog?.mode === 'delete' ? (
        <DeleteConfirmDialog title="删除 MCP 连接" targetName={dialog.connection.name}
          consequence="已发出的外部操作不会撤销，历史审批仍保留。"
          pending={working} error={mutation.error} onCancel={() => setDialog(null)}
          onConfirm={() => handleAction(() => deleteMCPConnection(dialog.connection.id), 'MCP 连接已删除', true)} />
      ) : null}
      {dialog?.mode === 'add' || dialog?.mode === 'edit' ? (
        <MCPConnectionDialog
          connection={dialog.mode === 'edit' ? dialog.connection : undefined} oauthAvailable={oauthAvailable}
          working={working} error={mutation.error} onClose={() => setDialog(null)}
          onSave={(input) => handleAction(() => saveMCPConnection(input, dialog.mode === 'edit' ? dialog.connection.id : undefined), 'MCP 连接已保存', true)} />
      ) : null}
      {dialog?.mode === 'revoke' ? (
        <Modal open title="解除 MCP 授权" dismissible={!working} onClose={() => setDialog(null)} className="max-w-sm">
          <div className="grid gap-3">
            <p className="text-muted-foreground text-sm wrap-anywhere">解除后，「{dialog.connection.name}」将停用，工具权限将清除。</p>
            {mutation.error ? <Alert>{describeError(mutation.error)}</Alert> : null}
            <div className="flex justify-end gap-2">
              <Button size="sm" variant="ghost" data-initial-focus disabled={working} onClick={() => setDialog(null)}>取消</Button>
              <Button size="sm" variant="destructive" disabled={working} onClick={() => {
                clearCallback()
                handleAction(() => revokeMCPOAuth(dialog.connection.id), 'MCP 授权已解除', true)
              }}>{working ? '解除中…' : '确认解除'}</Button>
            </div>
          </div>
        </Modal>
      ) : null}
      {dialog?.mode === 'trust' ? (
        <Modal open title="信任为只读" dismissible={!working} onClose={() => setDialog(null)} className="max-w-sm">
          <div className="grid gap-3">
            <p className="text-sm break-words">{dialog.connection.name} / {dialog.tool.name}</p>
            <p className="text-muted-foreground text-sm">确认工具无外部副作用后再信任。连接启用期间，Lore 可在对话中自动发送模型生成的参数。</p>
            {mutation.error ? <Alert>{describeError(mutation.error)}</Alert> : null}
            <div className="flex justify-end gap-2">
              <Button size="sm" variant="ghost" data-initial-focus disabled={working} onClick={() => setDialog(null)}>取消</Button>
              <Button size="sm" disabled={working} onClick={() => handleAction(
                () => setMCPPolicy(dialog.connection.id, dialog.tool, 'trusted_read'), '工具授权已更新', true,
              )}>确认信任</Button>
            </div>
          </div>
        </Modal>
      ) : null}
    </section>
  )
}
