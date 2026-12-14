import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Cable, ChevronDown, RefreshCw, Search, ShieldAlert, ShieldCheck, Trash2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'

import { describeError } from '@/api/errors'
import {
  deleteMCPConnection, fetchMCPConnections, mcpKeys, refreshMCPConnection, revokeMCPOAuth,
  saveMCPConnection, setMCPPermission, setMCPPolicy, startMCPOAuth, type MCPConfiguration,
} from '@/api/mcp'
import type { MCPConnection, MCPPermissionMode, MCPPolicy } from '@/api/types'
import { DeleteConfirmDialog } from '@/components/delete-confirm-dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Modal } from '@/components/ui/modal'
import { Select, type SelectOption } from '@/components/ui/select'
import { useToast } from '@/lib/toast'
import { useAuthorization } from '@/lib/use-authorization'
import { cn } from '@/lib/utils'

import { MCPConnectionDialog } from './mcp-connection-dialog'
import { SettingsPanel, Switch } from './settings-layout'

type MutationAction = () => Promise<unknown>
type Dialog =
  | { mode: 'edit' | 'delete' | 'revoke'; connection: MCPConnection }
  | { mode: 'permission'; connection: MCPConnection; permission: MCPPermissionMode }
  | { mode: 'trust'; connection: MCPConnection; tool: MCPConnection['tools'][number]; policy: 'trusted_read' | 'trusted_all' }

/** 与工具授权下拉一一对应；文案说明每种方式的后果，而不只是名字。 */
const policyOptions: readonly SelectOption[] = [
  { value: 'disabled', label: '禁用', description: 'Lore 不能调用' },
  { value: 'approval_required', label: '每次审批', description: '调用前先问你' },
  { value: 'trusted_read', label: '信任为只读', description: '自动发送参数' },
  { value: 'trusted_all', label: '允许所有工具', description: '读写都免审批' },
]

function policyOptionsFor(tool: MCPConnection['tools'][number]): readonly SelectOption[] {
  return tool.trusted_read_allowed
    ? policyOptions
    : policyOptions.filter((option) => option.value !== 'trusted_read')
}

const permissionOptions: readonly SelectOption[] = [
  { value: 'always_ask', label: '始终询问', description: '读取或更改前先询问' },
  { value: 'read_only', label: '允许只读工具', description: '读取免询问，写工具仍需审批' },
  { value: 'all', label: '允许所有工具', description: '所有操作免询问，风险更高' },
]

const permissionMessages: Record<MCPPermissionMode, string> = {
  always_ask: '已改为始终询问',
  read_only: '已允许只读工具自动执行；写工具仍需审批',
  all: '已允许所有工具自动执行；外部操作将不再逐次确认',
}

function permissionOptionsFor(connection: MCPConnection): readonly SelectOption[] {
  const value = connection.permission ?? 'unset'
  if (value === 'custom' || value === 'unset') {
    return [...permissionOptions, {
      value,
      label: value === 'custom' ? '自定义' : '未设置',
      description: value === 'custom' ? '当前由逐工具设置决定' : '刷新工具目录后可设置',
      disabled: true,
    }]
  }
  return permissionOptions
}

/**
 * 自定义 MCP 连接列表：只展示用户手动添加的连接；内置服务商连接默认隐藏，
 * 由服务商卡片的「管理」通过 mcp_manage 按需展开。工具授权与各类弹框仍在这里。
 * 「添加连接」按钮在区块标题上，由设置页持有开关（dialogOpen）；
 * 部署未启用 MCP 时卡片忽略这个开关，不会弹出注定保存失败的表单。
 */
export function MCPConnectionsCard({
  dialogOpen,
  onDialogOpenChange,
}: {
  dialogOpen: boolean
  onDialogOpenChange: (open: boolean) => void
}) {
  const query = useQuery({ queryKey: mcpKeys.all, queryFn: ({ signal }) => fetchMCPConnections(signal) })
  const queryClient = useQueryClient()
  const notify = useToast()
  const [params, setParams] = useSearchParams()
  const callback = params.get('mcp_oauth')
  const callbackId = Number(params.get('mcp_connection_id'))
  const isProviderCallback = Number.isInteger(callbackId) && callbackId > 0
  const managedParam = Number(params.get('mcp_manage'))
  const managedId = Number.isInteger(managedParam) && managedParam > 0 ? managedParam : null
  const [dialog, setDialog] = useState<Dialog | null>(null)
  // 工具列表默认折叠：一个连接可能有几十个工具，全部平铺会把下面的区块挤出视野。
  const [expanded, setExpanded] = useState<ReadonlySet<number>>(() => new Set())
  const [toolSearch, setToolSearch] = useState<Record<number, string>>({})
  const toggleExpanded = (id: number) =>
    setExpanded((current) => {
      const next = new Set(current)
      if (next.has(id)) {
        next.delete(id)
      } else {
        next.add(id)
      }
      return next
    })
  const authorization = useAuthorization(startMCPOAuth)
  const mutation = useMutation({
    mutationFn: (action: MutationAction) => action(),
    gcTime: 0,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: mcpKeys.all }),
    onError: (error) => notify(`MCP 操作失败：${describeError(error)}`, 'error'),
  })
  const working = mutation.isPending || authorization.isPending
  const oauthAvailable = query.data?.oauth_available === true

  function clearCallback() {
    if (callback !== 'failed' && callback !== 'authorized') return
    if (isProviderCallback) return
    const next = new URLSearchParams(params)
    next.delete('mcp_oauth')
    setParams(next, { replace: true })
  }

  // OAuth 回调结果通过查询参数带回：提示一次并清掉参数，刷新不重复弹。
  // 清参后 callback 变为 null，effect 会再次执行并直接返回。
  useEffect(() => {
    if ((callback !== 'authorized' && callback !== 'failed') || isProviderCallback) return
    if (callback === 'authorized') {
      notify('MCP 授权成功')
    } else {
      notify('MCP 授权失败，请重试。', 'error')
    }
    const next = new URLSearchParams(params)
    next.delete('mcp_oauth')
    setParams(next, { replace: true })
  }, [callback, isProviderCallback, notify, params, setParams])

  const authorizationError = authorization.error
  useEffect(() => {
    if (authorizationError) {
      notify(`MCP 授权失败：${describeError(authorizationError)}`, 'error')
    }
  }, [authorizationError, notify])

  // 外部打开新增弹框时，清掉上一次操作留下的进行中状态和错误。
  // 只在"关 → 开"的那一刻执行；reset 是稳定引用，不依赖每次渲染都新建的结果对象。
  const resetAuthorization = authorization.reset
  const resetMutation = mutation.reset
  const wasDialogOpen = useRef(dialogOpen)
  useEffect(() => {
    if (dialogOpen && !wasDialogOpen.current) {
      resetAuthorization()
      resetMutation()
    }
    wasDialogOpen.current = dialogOpen
  }, [dialogOpen, resetAuthorization, resetMutation])

  function openDialog(next: Dialog) {
    authorization.reset()
    mutation.reset()
    setDialog(next)
  }

  /** closeDialog 用于弹框流程：成功后由调用方决定关闭哪个弹框。 */
  function handleAction(action: MutationAction, message: string, closeDialog = false, onDone?: () => void) {
    authorization.reset()
    mutation.mutate(action, {
      onSuccess: () => {
        if (closeDialog) {
          mutation.reset()
          setDialog(null)
        }
        notify(message)
        onDone?.()
      },
    })
  }

  function authorize(id: number) {
    clearCallback()
    mutation.reset()
    authorization.start(id)
  }

  function changePermission(connection: MCPConnection, value: string) {
    if (value !== 'always_ask' && value !== 'read_only' && value !== 'all') {
      return
    }
    if (value === 'all') {
      openDialog({ mode: 'permission', connection, permission: value })
      return
    }
    handleAction(() => setMCPPermission(connection.id, value), permissionMessages[value])
  }

  const allItems = query.data?.items ?? []
  const items = allItems.filter((connection) => typeof connection.provider !== 'number' || connection.id === managedId)
  const hiddenProviderCount = allItems.length - items.length
  const mcpEnabled = query.data?.enabled === true

  // 从服务商卡片点「管理」后，连接行在下方渲染，滚动到可视区域。
  useEffect(() => {
    if (!managedId) return
    document.getElementById(`mcp-connection-${managedId}`)?.scrollIntoView?.({ block: 'start' })
  }, [managedId])

  return (
    <SettingsPanel aria-busy={query.isPending}>
      {query.isPending ? (
        <p role="status" className="px-4 py-6 text-xs text-tertiary">读取中…</p>
      ) : query.error ? (
        <div role="alert" className="flex flex-wrap items-center justify-between gap-3 px-4 py-5">
          <p className="min-w-0 text-xs break-words text-danger">{describeError(query.error)}</p>
          <Button size="sm" variant="outline" disabled={query.isFetching} onClick={() => void query.refetch()}>重试</Button>
        </div>
      ) : query.data?.enabled === false ? (
        <p className="px-4 py-6 text-xs text-tertiary">此部署未启用 MCP。</p>
      ) : items.length === 0 ? (
        <p className="px-4 py-6 text-xs leading-5 text-tertiary">
          {hiddenProviderCount > 0 ? '还没有自定义连接。内置服务商连接可在上方卡片中管理。' : '还没有外部连接。添加后，Lore 可以在对话中调用其中的工具。'}
        </p>
      ) : (
        <ul className="divide-y divide-border">
          {items.map((connection) => {
            const oauth = connection.auth_mode === 'oauth'
            const authorized = connection.oauth_status === 'authorized'
            const ready = !oauth || authorized
            const authorizing = authorization.isPending && authorization.variables === connection.id
            const permission = connection.permission ?? 'unset'
            const hasSupportedTools = connection.tools.some((tool) => !tool.unsupported_reason)
            const keyword = (toolSearch[connection.id] ?? '').trim().toLowerCase()
            const visibleTools = keyword
              ? connection.tools.filter(
                  (tool) =>
                    tool.name.toLowerCase().includes(keyword) ||
                    tool.description?.toLowerCase().includes(keyword),
                )
              : connection.tools
            return (
              <li id={`mcp-connection-${connection.id}`} key={connection.id} className="scroll-mt-6 px-4 py-3">
                <div className="flex items-center gap-3">
                  <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-surface-hover text-secondary">
                    <Cable size={15} />
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-[13px] font-medium break-words text-primary">{connection.name}</span>
                      {typeof connection.provider === 'number' ? <span className="text-[11px] text-tertiary">内置</span> : null}
                      {oauth ? (
                        <span className={authorized ? 'text-[11px] text-success' : 'text-[11px] text-warning'}>
                          {authorized ? '已授权' : '待授权'}
                        </span>
                      ) : null}
                      {ready && connection.tools.length > 0 ? (
                        <button
                          type="button"
                          aria-expanded={expanded.has(connection.id)}
                          onClick={() => toggleExpanded(connection.id)}
                          className="inline-flex items-center gap-1 rounded-full border border-border px-2 py-px text-[11px] text-tertiary transition-colors hover:border-border-hover hover:text-primary"
                        >
                          <ChevronDown className={cn('size-3 transition-transform', expanded.has(connection.id) && 'rotate-180')} aria-hidden="true" />
                          {connection.tools.length} 个工具
                        </button>
                      ) : null}
                    </div>
                    <p className="truncate text-xs text-tertiary" title={connection.endpoint}>{connection.endpoint}</p>
                    {oauth && connection.oauth_issuer ? (
                      <p className="truncate text-xs text-tertiary" title={connection.oauth_issuer}>{connection.oauth_issuer}</p>
                    ) : null}
                    {ready && connection.tools.length > 0 ? (
                      <div className="mt-1.5 flex flex-wrap items-center gap-2">
                        <span className="text-[11px] text-tertiary">权限</span>
                        <Select
                          ariaLabel={`${connection.name} 的权限`}
                          value={permission}
                          options={permissionOptionsFor(connection)}
                          disabled={working || !hasSupportedTools}
                          align="left"
                          onChange={(value) => changePermission(connection, value)}
                        />
                        {permission === 'all' ? <span className="text-[11px] text-warning">所有工具免审批</span> : null}
                      </div>
                    ) : null}
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    {/* 一行里操作很多：授权相关的两个降为弱化样式，让「测试并刷新」和开关保持突出。 */}
                    {oauth && oauthAvailable ? (
                      <Button size="sm" variant="ghost" className="text-tertiary hover:text-primary" disabled={working} onClick={() => authorize(connection.id)}>
                        {authorizing ? '正在打开授权页面…' : authorized ? '重新授权' : '授权'}
                      </Button>
                    ) : null}
                    {ready ? (
                      <Button size="sm" variant="ghost" disabled={working} onClick={() => handleAction(() => refreshMCPConnection(connection.id), 'MCP 工具目录已刷新')}>
                        <RefreshCw aria-hidden="true" />
                        测试并刷新
                      </Button>
                    ) : null}
                    {oauth && authorized ? (
                      <Button size="sm" variant="ghost" className="text-tertiary hover:text-primary" disabled={working} onClick={() => openDialog({ mode: 'revoke', connection })}>解除授权</Button>
                    ) : null}
                    <Button size="sm" variant="ghost" disabled={working} onClick={() => openDialog({ mode: 'edit', connection })}>编辑</Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      className="text-tertiary hover:text-danger"
                      disabled={working}
                      onClick={() => openDialog({ mode: 'delete', connection })}
                    >
                      <Trash2 aria-hidden="true" />
                      删除
                    </Button>
                    {/* 未就绪（OAuth 尚未授权）时没有"启用"可言：不渲染，而不是渲染一个禁用的开关 */}
                    {ready ? (
                      <Switch
                        ariaLabel={`启用 ${connection.name}`}
                        checked={connection.enabled}
                        disabled={working}
                        onChange={(enabled) =>
                          handleAction(() => saveMCPConnection({ enabled }, connection.id), enabled ? 'MCP 连接已启用' : 'MCP 连接已停用')
                        }
                      />
                    ) : null}
                  </div>
                </div>

                {ready && connection.tools.length > 0 && expanded.has(connection.id) ? (
                  <div className="mt-3">
                    {connection.tools.length > 6 ? (
                      <div className="relative mb-2">
                        <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-tertiary" aria-hidden="true" />
                        <Input
                          aria-label={`搜索 ${connection.name} 的工具`}
                          placeholder="搜索工具…"
                          value={toolSearch[connection.id] ?? ''}
                          onChange={(event) =>
                            setToolSearch((current) => ({ ...current, [connection.id]: event.target.value }))
                          }
                          className="h-7 pl-7 text-xs"
                        />
                      </div>
                    ) : null}
                    {visibleTools.length === 0 ? (
                      <p className="px-1 py-3 text-xs text-tertiary">没有匹配的工具。</p>
                    ) : (
                    <ul aria-label={`${connection.name}的工具`} className="divide-y divide-border rounded-lg border border-border">
                    {visibleTools.map((tool) => (
                      <li key={tool.id} className="flex items-start gap-3 py-2 pe-2 ps-3">
                        <div className="min-w-0 flex-1 pt-0.5">
                          {tool.description ? (
                            <details className="text-xs">
                              <summary className="cursor-pointer font-medium break-words text-primary">{tool.name}</summary>
                              <p className="mt-1 break-words text-tertiary">{tool.description}</p>
                            </details>
                          ) : (
                            <p className="font-medium break-words text-primary">{tool.name}</p>
                          )}
                        </div>
                        {tool.unsupported_reason ? (
                          <span className="pt-1 text-[11px] text-tertiary">参数格式不受支持</span>
                        ) : (
                          <Select
                            ariaLabel={`${tool.name} 的授权方式`}
                            value={tool.policy}
                            options={policyOptionsFor(tool)}
                            disabled={working}
                            align="right"
                            onChange={(value) => {
                              const policy = value as MCPPolicy
                              if (policy === 'trusted_read' || policy === 'trusted_all') {
                                openDialog({ mode: 'trust', connection, tool, policy })
                                return
                              }
                              handleAction(() => setMCPPolicy(connection.id, tool, policy), '工具授权已更新')
                            }}
                          />
                        )}
                      </li>
                    ))}
                    </ul>
                    )}
                  </div>
                ) : null}
              </li>
            )
          })}
        </ul>
      )}

      {dialog?.mode === 'delete' ? (
        <DeleteConfirmDialog title="删除 MCP 连接" targetName={dialog.connection.name}
          consequence="已发出的外部操作不会撤销，历史审批仍保留。"
          pending={working} onCancel={() => setDialog(null)}
          onConfirm={() => handleAction(() => deleteMCPConnection(dialog.connection.id), 'MCP 连接已删除', true)} />
      ) : null}
      {dialogOpen && mcpEnabled ? (
        <MCPConnectionDialog
          oauthAvailable={oauthAvailable}
          working={working} onClose={() => onDialogOpenChange(false)}
          onSave={(input) => handleAction(() => saveMCPConnection(input as MCPConfiguration), 'MCP 连接已保存', false, () => onDialogOpenChange(false))} />
      ) : null}
      {dialog?.mode === 'edit' ? (
        <MCPConnectionDialog
          connection={dialog.connection} oauthAvailable={oauthAvailable}
          working={working} onClose={() => setDialog(null)}
          onSave={(input) => handleAction(() => saveMCPConnection(input, dialog.connection.id), 'MCP 连接已保存')} />
      ) : null}
      {dialog?.mode === 'revoke' ? (
        <Modal open title="解除 MCP 授权" dismissible={!working} onClose={() => setDialog(null)} className="max-w-sm">
          <p className="text-sm leading-6 text-secondary">
            解除后，「<span className="text-primary">{dialog.connection.name}</span>」将停用，工具权限将清除。
          </p>
          <div className="mt-6 flex justify-end gap-2">
            <Button size="sm" variant="ghost" data-initial-focus disabled={working} onClick={() => setDialog(null)}>取消</Button>
            <Button size="sm" variant="destructive" disabled={working} onClick={() => {
              clearCallback()
              handleAction(() => revokeMCPOAuth(dialog.connection.id), 'MCP 授权已解除', true)
            }}>{working ? '解除中…' : '确认解除'}</Button>
          </div>
        </Modal>
      ) : null}
      {dialog?.mode === 'permission' ? (
        <Modal open title="允许所有工具" dismissible={!working} onClose={() => setDialog(null)} className="max-w-sm">
          <div className="flex items-start gap-3">
            <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-warning/10 text-warning">
              <ShieldAlert className="size-4" aria-hidden="true" />
            </span>
            <div className="min-w-0 space-y-2 text-sm leading-6 text-secondary">
              <p className="break-words text-primary">{dialog.connection.name}</p>
              <p>开启后，Lore 可以直接执行该连接的全部受支持工具，包括写入和删除类操作，不再逐次询问。</p>
              <p>外部操作可能立即生效且无法撤销。请只在你信任该服务和当前任务时开启。</p>
            </div>
          </div>
          <div className="mt-6 flex justify-end gap-2">
            <Button size="sm" variant="ghost" data-initial-focus disabled={working} onClick={() => setDialog(null)}>取消</Button>
            <Button size="sm" variant="destructive" disabled={working} onClick={() => handleAction(
              () => setMCPPermission(dialog.connection.id, dialog.permission), permissionMessages[dialog.permission], true,
            )}>{working ? '开启中…' : '确认允许'}</Button>
          </div>
        </Modal>
      ) : null}
      {dialog?.mode === 'trust' ? (
        <Modal open title={dialog.policy === 'trusted_all' ? '允许所有工具' : '信任为只读'} dismissible={!working}
          onClose={() => setDialog(null)} className="max-w-sm">
          <div className="flex items-start gap-3">
            <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-warning/10 text-warning">
              {dialog.policy === 'trusted_all'
                ? <ShieldAlert className="size-4" aria-hidden="true" />
                : <ShieldCheck className="size-4" aria-hidden="true" />}
            </span>
            <div className="min-w-0 space-y-2 text-sm leading-6 text-secondary">
              <p className="break-words text-primary">{dialog.connection.name} / {dialog.tool.name}</p>
              {dialog.policy === 'trusted_all' ? (
                <>
                  <p>该工具将不再逐次询问，包括写入和删除类操作。外部操作可能立即生效且无法撤销。</p>
                  <p>只在你信任该服务和当前任务时允许。</p>
                </>
              ) : (
                <p>确认工具无外部副作用后再信任。连接启用期间，Lore 可在对话中自动发送模型生成的参数。</p>
              )}
            </div>
          </div>
          <div className="mt-6 flex justify-end gap-2">
            <Button size="sm" variant="ghost" data-initial-focus disabled={working} onClick={() => setDialog(null)}>取消</Button>
            <Button size="sm" variant={dialog.policy === 'trusted_all' ? 'destructive' : 'default'} disabled={working}
              onClick={() => handleAction(
                () => setMCPPolicy(dialog.connection.id, dialog.tool, dialog.policy),
                dialog.policy === 'trusted_all' ? '已允许该工具自动执行；外部操作将不再逐次确认' : '工具授权已更新',
                true,
              )}>{dialog.policy === 'trusted_all' ? '确认允许' : '确认信任'}</Button>
          </div>
        </Modal>
      ) : null}
    </SettingsPanel>
  )
}
