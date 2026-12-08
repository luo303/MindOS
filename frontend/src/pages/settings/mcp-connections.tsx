import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus } from 'lucide-react'
import { useState, type FormEvent } from 'react'

import { describeError } from '@/api/errors'
import { deleteMCPConnection, fetchMCPConnections, mcpKeys, refreshMCPConnection, saveMCPConnection, setMCPPolicy } from '@/api/mcp'
import type { MCPConnection, MCPPolicy } from '@/api/types'
import { DeleteConfirmDialog } from '@/components/delete-confirm-dialog'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Modal } from '@/components/ui/modal'
import { useToast } from '@/lib/toast'

type MutationAction = () => Promise<unknown>
type Dialog =
  | { mode: 'add' }
  | { mode: 'edit' | 'delete'; connection: MCPConnection }
  | { mode: 'trust'; connection: MCPConnection; tool: MCPConnection['tools'][number] }

export function MCPConnectionsCard() {
  const query = useQuery({ queryKey: mcpKeys.all, queryFn: ({ signal }) => fetchMCPConnections(signal) })
  const queryClient = useQueryClient()
  const notify = useToast()
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const mutation = useMutation({
    mutationFn: (action: MutationAction) => action(),
    gcTime: 0,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: mcpKeys.all }),
  })
  const working = mutation.isPending

  function openDialog(next: Dialog) {
    mutation.reset()
    setDialog(next)
  }

  function handleAction(action: MutationAction, message: string, closeDialog = false) {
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
      {query.isPending ? <p role="status" className="text-muted-foreground text-sm">读取中…</p> : null}
      {query.isError ? <Alert>{describeError(query.error)} <Button size="sm" variant="ghost" disabled={query.isFetching} onClick={() => void query.refetch()}>重试</Button></Alert> : null}
      {query.data?.enabled === false ? <p className="text-muted-foreground text-sm">此部署未启用 MCP</p> : null}
      {!dialog && mutation.error ? <Alert>{describeError(mutation.error)}</Alert> : null}
      {query.data?.items.length ? (
        <div className="divide-y border-y">
          {query.data.items.map((connection) => (
            <article key={connection.id} className="min-w-0 space-y-2 py-3">
              <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="min-w-0 space-y-1">
                  <h3 className="font-medium wrap-anywhere">{connection.name}</h3>
                  <p className="text-muted-foreground text-xs wrap-anywhere">{connection.endpoint}</p>
                </div>
                <div className="flex flex-wrap items-center gap-x-1 gap-y-2">
                  <Button size="sm" variant="outline" disabled={working} onClick={() => handleAction(() => refreshMCPConnection(connection.id), 'MCP 工具目录已刷新')}>
                    测试并刷新
                  </Button>
                  <Button size="sm" variant="ghost" disabled={working} onClick={() => openDialog({ mode: 'edit', connection })}>编辑</Button>
                  <Button size="sm" variant="ghost" disabled={working} onClick={() => openDialog({ mode: 'delete', connection })}>删除</Button>
                  <label className="flex min-h-9 cursor-pointer items-center gap-1.5 px-2 text-sm has-disabled:cursor-default has-disabled:opacity-50"
                    title="Lore 可在对话中向此服务发送已授权的工具参数">
                    <input type="checkbox" className="size-4 accent-primary" aria-label={`启用 ${connection.name}`} checked={connection.enabled} disabled={working}
                      onChange={(event) => {
                        const enabled = event.target.checked
                        handleAction(() => saveMCPConnection({ enabled }, connection.id), enabled ? 'MCP 连接已启用' : 'MCP 连接已停用')
                      }} />
                    用于对话
                  </label>
                </div>
              </div>
              {connection.tools.length ? (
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
          ))}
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
          connection={dialog.mode === 'edit' ? dialog.connection : undefined} working={working} error={mutation.error}
          onClose={() => setDialog(null)} onSave={(action) => handleAction(action, 'MCP 连接已保存', true)} />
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

type FormProps = {
  connection?: MCPConnection
  working: boolean
  error: Error | null
  onClose: () => void
  onSave: (action: MutationAction) => void
}

function MCPConnectionDialog({ connection, working, error, onClose, onSave }: FormProps) {
  const [clearToken, setClearToken] = useState(false)

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (working) return
    const fields = new FormData(event.currentTarget)
    const name = String(fields.get('name') ?? '').trim()
    const endpoint = String(fields.get('endpoint') ?? '').trim()
    const token = String(fields.get('token') ?? '').trim()
    const input = { name, endpoint, ...(clearToken || token ? { bearer_token: clearToken ? '' : token } : {}) }
    onSave(() => saveMCPConnection(input, connection?.id))
  }

  return (
    <Modal open title={connection ? '编辑 MCP 连接' : '添加 MCP 连接'} onClose={onClose} dismissible={!working} className="max-w-lg">
      <form onSubmit={handleSubmit} className="grid gap-4" aria-busy={working}>
        <fieldset disabled={working} className="grid gap-3">
          <label className="grid gap-1 text-sm">连接名称<Input name="name" data-initial-focus required maxLength={100} defaultValue={connection?.name} /></label>
          <label className="grid gap-1 text-sm">公网 HTTPS MCP 端点<Input name="endpoint" type="url" placeholder="https://example.com/mcp" required defaultValue={connection?.endpoint} /></label>
          <label className="grid gap-1 text-sm">Bearer 令牌（可选）<Input name="token" type="password" autoComplete="new-password" disabled={clearToken}
            placeholder={connection?.has_bearer_token ? '留空保留已保存令牌' : undefined} /></label>
          {connection?.has_bearer_token ? (
            <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={clearToken} onChange={(event) => setClearToken(event.target.checked)} />清除已有令牌</label>
          ) : null}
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
