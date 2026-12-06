import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plug, Plus, RefreshCw } from 'lucide-react'
import { useState, type FormEvent } from 'react'

import { describeError } from '@/api/errors'
import { deleteMCPConnection, fetchMCPConnections, mcpKeys, refreshMCPConnection, saveMCPConnection, setMCPPolicy } from '@/api/mcp'
import type { MCPConnection, MCPPolicy } from '@/api/types'
import { DeleteConfirmDialog } from '@/components/delete-confirm-dialog'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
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
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: mcpKeys.all })
    },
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
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 id="mcp-heading" className="flex items-center gap-2 font-semibold"><Plug className="size-4" aria-hidden="true" /> MCP 连接</h2>
          <p className="text-muted-foreground mt-1 text-sm">为 Lore 接入外部工具。新连接和新工具默认关闭。</p>
        </div>
        {query.data?.enabled ? (
          <Button type="button" size="sm" variant="outline" disabled={working} onClick={() => openDialog({ mode: 'add' })}>
            <Plus aria-hidden="true" /> 添加 MCP 连接
          </Button>
        ) : null}
      </div>
      {query.isPending ? <p role="status" className="text-muted-foreground text-sm">正在读取 MCP 连接…</p> : null}
      {query.isError ? <Alert>{describeError(query.error)} <Button size="sm" variant="ghost" onClick={() => void query.refetch()}>重新读取 MCP 连接</Button></Alert> : null}
      {query.data?.enabled === false ? <p className="text-muted-foreground text-sm">此部署未启用 MCP。部署者可通过 MCP_ENABLED 开启。</p> : null}
      {query.data?.enabled && !query.data.items.length ? <p className="text-muted-foreground text-sm">添加公网 HTTPS 连接后，先测试并刷新工具，再选择每个工具的授权方式。</p> : null}
      {!dialog && mutation.error ? <Alert>{describeError(mutation.error)}</Alert> : null}
      {query.data?.items.map((connection) => (
        <article key={connection.id} className="flex min-w-0 flex-col gap-3 rounded-xl border p-3 sm:p-4">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="font-medium break-words">{connection.name}</h3>
            <Badge variant="secondary">{connection.enabled ? '已启用' : '未启用'}</Badge>
            {connection.has_bearer_token ? <Badge variant="outline">已配置令牌</Badge> : null}
          </div>
          <p className="text-muted-foreground text-xs break-all">{connection.endpoint}</p>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="outline" disabled={working} onClick={() => handleAction(() => refreshMCPConnection(connection.id), 'MCP 工具目录已刷新')}>
              <RefreshCw aria-hidden="true" /> 测试并刷新
            </Button>
            <Button size="sm" variant="outline" disabled={working} onClick={() => handleAction(() => saveMCPConnection({ enabled: !connection.enabled }, connection.id), connection.enabled ? 'MCP 连接已停用' : 'MCP 连接已启用')}>
              {connection.enabled ? '停用连接' : '启用连接'}
            </Button>
            <Button size="sm" variant="ghost" disabled={working} onClick={() => openDialog({ mode: 'edit', connection })}>编辑</Button>
            <Button size="sm" variant="ghost" disabled={working} onClick={() => openDialog({ mode: 'delete', connection })}>删除</Button>
          </div>
          {connection.tools.length ? (
            <ul aria-label={`${connection.name}的工具`} className="grid gap-2 border-t pt-3">
              {connection.tools.map((tool) => (
                <li key={tool.id} className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0 flex-1 break-words">
                    <p className="text-sm font-medium">{tool.name}</p>
                    <p className="text-muted-foreground text-xs">{tool.description}</p>
                    {tool.unsupported_reason ? <p className="text-muted-foreground text-xs">此参数格式不受支持</p> : null}
                  </div>
                  <select aria-label={`${tool.name} 的授权方式`} value={tool.policy} disabled={working || Boolean(tool.unsupported_reason)}
                    className="bg-background max-w-full rounded-md border px-2 py-1.5 text-sm"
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
                </li>
              ))}
            </ul>
          ) : <p className="text-muted-foreground text-sm">还没有工具，请测试并刷新。</p>}
        </article>
      ))}
      {dialog?.mode === 'delete' ? (
        <DeleteConfirmDialog title="删除 MCP 连接" targetName={dialog.connection.name}
          consequence="工具将不可用，历史审批仍保留；已发出的外部操作不会撤销。"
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
            <p className="text-muted-foreground text-sm">仅在确认此工具没有外部副作用时启用。选择此连接的轮次中，Lore 可自动向目标服务发送模型生成的参数。</p>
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
          <label className="grid gap-1 text-sm">Streamable HTTP 地址<Input name="endpoint" type="url" placeholder="https://example.com/mcp" required defaultValue={connection?.endpoint} /></label>
          <label className="grid gap-1 text-sm">Bearer 令牌（可选）<Input name="token" type="password" autoComplete="new-password" disabled={clearToken}
            placeholder={connection?.has_bearer_token ? '留空保留已保存令牌' : '不会回显或发给模型'} /></label>
          {connection?.has_bearer_token ? (
            <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={clearToken} onChange={(event) => setClearToken(event.target.checked)} />清除已有令牌</label>
          ) : null}
        </fieldset>
        <p className="text-muted-foreground text-xs">不接受控制台页面、私网地址或带令牌的 URL。修改地址时应替换或清除旧令牌。</p>
        {error ? <Alert>{describeError(error)}</Alert> : null}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" disabled={working} onClick={onClose}>取消</Button>
          <Button type="submit" disabled={working}>{working ? '保存中…' : '保存连接'}</Button>
        </div>
      </form>
    </Modal>
  )
}
