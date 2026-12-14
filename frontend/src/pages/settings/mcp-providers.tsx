import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowUpRight, PlugZap, RefreshCw, Settings2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'

import { describeError } from '@/api/errors'
import {
  completeProviderOAuthReturn, connectMCPProvider, fetchMCPConnections, fetchMCPProviders,
  mcpKeys, refreshMCPConnection, saveMCPConnection,
} from '@/api/mcp'
import type { MCPConnection, MCPProvider } from '@/api/types'
import { Button } from '@/components/ui/button'
import { useToast } from '@/lib/toast'
import { cn } from '@/lib/utils'

import { SettingsPanel, SettingsSection, Switch } from './settings-layout'

type ProviderState = 'unavailable' | 'connectable' | 'pending' | 'authorized'
type ConnectAttempt = { id: number; version: number }

const providerStates = {
  unavailable: { label: '部署方未配置', badge: 'border-border bg-surface-hover text-tertiary' },
  connectable: { label: '可连接', badge: 'border-accent/30 bg-accent/10 text-accent' },
  pending: { label: '待授权', badge: 'border-warning/30 bg-warning/10 text-warning' },
  authorized: { label: '已授权', badge: 'border-success/30 bg-success/10 text-success' },
} as const

function providerState(provider: MCPProvider, connection?: MCPConnection): ProviderState {
  if (!provider.enabled || !provider.configured) return 'unavailable'
  if (!connection) return 'connectable'
  return connection.oauth_status === 'authorized' ? 'authorized' : 'pending'
}

function permissionLabel(connection: MCPConnection) {
  switch (connection.permission) {
    case 'always_ask':
      return '始终询问'
    case 'read_only':
      return '只读免询问'
    case 'all':
      return '全部免审批'
    case 'custom':
      return '自定义权限'
    default:
      return '权限未设置'
  }
}

function officialDocs(raw: string) {
  try {
    const url = new URL(raw)
    return url.protocol === 'https:' && !url.username && !url.password ? url.href : undefined
  } catch {
    return undefined
  }
}

/** 只保存本标签页发起的连接 ID 和版本，不保存令牌或任何凭据。 */
function readAttempt(): ConnectAttempt | null {
  try {
    const raw = sessionStorage.getItem('mindos.mcp.connectAttempt')
    if (!raw) return null
    const value = JSON.parse(raw) as Partial<ConnectAttempt>
    return Number.isInteger(value.id) && Number.isInteger(value.version) ? value as ConnectAttempt : null
  } catch {
    return null
  }
}

function writeAttempt(attempt: ConnectAttempt | null) {
  try {
    if (attempt) sessionStorage.setItem('mindos.mcp.connectAttempt', JSON.stringify(attempt))
    else sessionStorage.removeItem('mindos.mcp.connectAttempt')
  } catch {
    // sessionStorage 不可用时仍可授权，只是回到设置页后需要手动刷新和启用。
  }
}

/** 内置服务商卡片：每张卡片独立展示服务商状态与连接操作。 */
export function MCPProvidersCard() {
  const providersQuery = useQuery({ queryKey: mcpKeys.providers, queryFn: ({ signal }) => fetchMCPProviders(signal) })
  const connectionsQuery = useQuery({ queryKey: mcpKeys.all, queryFn: ({ signal }) => fetchMCPConnections(signal) })
  const queryClient = useQueryClient()
  const notify = useToast()
  const [params, setParams] = useSearchParams()
  const [pendingSlug, setPendingSlug] = useState<string | null>(null)
  const callback = params.get('mcp_oauth')
  const callbackId = Number(params.get('mcp_connection_id'))
  const managedParam = Number(params.get('mcp_manage'))
  const managedId = Number.isInteger(managedParam) && managedParam > 0 ? managedParam : null
  const connections = connectionsQuery.data?.items ?? []
  const providers = providersQuery.data?.items ?? []
  const oauthAvailable = connectionsQuery.data?.oauth_available === true && providersQuery.data?.oauth_available === true
  const byProvider = new Map<number, MCPConnection>()
  for (const connection of connections) {
    if (typeof connection.provider === 'number') byProvider.set(connection.provider, connection)
  }

  const connect = useMutation({
    mutationFn: connectMCPProvider,
    gcTime: 0,
    onError: (error) => {
      writeAttempt(null)
      notify(`MCP 服务商连接失败：${describeError(error)}`, 'error')
    },
    onSettled: () => setPendingSlug(null),
  })
  const action = useMutation({
    mutationFn: (run: () => Promise<unknown>) => run(),
    gcTime: 0,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: mcpKeys.all }),
    onError: (error) => notify(`MCP 服务商操作失败：${describeError(error)}`, 'error'),
  })
  const finalize = useMutation({
    mutationFn: async (attempt: ConnectAttempt) => {
      // 回调 ID 只作定位；从账号自己的连接列表确认这次授权真的产出新版本。
      const connection = await completeProviderOAuthReturn(attempt)
      if (connection.tools.length === 0) await refreshMCPConnection(connection.id)
      await saveMCPConnection({ enabled: true }, connection.id)
    },
    onSuccess: () => notify('MCP 服务商已就绪'),
    onError: (error) => notify(`未能自动启用 MCP：${describeError(error)}；可在卡片中重试「测试并刷新」`, 'error'),
    onSettled: () => queryClient.invalidateQueries({ queryKey: mcpKeys.all }),
  })
  const working = connect.isPending || action.isPending || finalize.isPending

  const handledCallback = useRef('')
  useEffect(() => {
    if (callback !== 'authorized' && callback !== 'failed') return
    const marker = `${callback}:${callbackId}`
    if (handledCallback.current === marker) return
    handledCallback.current = marker
    if (callback === 'failed') {
      writeAttempt(null)
      notify('MCP 授权失败，请重试。', 'error')
    } else {
      notify('MCP 授权成功')
      const attempt = readAttempt()
      writeAttempt(null)
      if (attempt && attempt.id === callbackId) finalize.mutate(attempt)
    }
    const next = new URLSearchParams(params)
    next.delete('mcp_oauth')
    next.delete('mcp_connection_id')
    setParams(next, { replace: true })
  }, [callback, callbackId, finalize, notify, params, setParams])

  function handleConnect(provider: MCPProvider) {
    setPendingSlug(provider.slug)
    connect.mutate(provider.slug, {
      onSuccess: ({ connection, authorization_url }) => {
        // 后端可能新建或复用连接；以响应为准记录这次授权对应的连接版本。
        writeAttempt({ id: connection.id, version: connection.version })
        window.location.assign(authorization_url)
      },
    })
  }

  function runAction(run: () => Promise<unknown>, message: string) {
    action.mutate(run, { onSuccess: () => notify(message) })
  }

  function toggleManage(connection: MCPConnection) {
    const next = new URLSearchParams(params)
    if (next.get('mcp_manage') === String(connection.id)) next.delete('mcp_manage')
    else next.set('mcp_manage', String(connection.id))
    setParams(next, { replace: true })
  }

  if (providersQuery.isPending) {
    return (
      <SettingsSection id="settings-mcp-providers" title="内置服务" description="部署方配置的常用 MCP 服务商，无需填写端点或客户端凭据。">
        <SettingsPanel aria-busy aria-label="内置服务状态">
          <p role="status" className="px-4 py-6 text-xs text-tertiary">读取服务商…</p>
        </SettingsPanel>
      </SettingsSection>
    )
  }
  if (providersQuery.data?.enabled === false) return null
  if (providersQuery.error || connectionsQuery.error) {
    return (
      <SettingsSection id="settings-mcp-providers" title="内置服务" description="部署方配置的常用 MCP 服务商，无需填写端点或客户端凭据。">
        <SettingsPanel aria-label="内置服务状态">
          <div role="alert" className="flex flex-wrap items-center justify-between gap-3 px-4 py-5">
            <p className="min-w-0 text-xs break-words text-danger">{describeError(providersQuery.error ?? connectionsQuery.error)}</p>
            <Button size="sm" variant="outline" disabled={providersQuery.isFetching || connectionsQuery.isFetching}
              onClick={() => { void providersQuery.refetch(); void connectionsQuery.refetch() }}>重试</Button>
          </div>
        </SettingsPanel>
      </SettingsSection>
    )
  }

  return (
    <SettingsSection id="settings-mcp-providers" title="内置服务" description="部署方配置的常用 MCP 服务商，无需填写端点或客户端凭据。">
      {providers.length === 0 ? (
        <SettingsPanel aria-label="内置服务状态">
          <p className="px-4 py-6 text-xs text-tertiary">此部署暂无内置服务商。</p>
        </SettingsPanel>
      ) : (
        <ul aria-label="内置 MCP 服务商" aria-busy={connectionsQuery.isPending} className="grid gap-3 sm:grid-cols-2">
          {providers.map((provider) => {
            const connection = byProvider.get(provider.id)
            const state = providerState(provider, connection)
            const isAuthorized = connection?.oauth_status === 'authorized'
            const isManaged = connection?.id === managedId
            const canConnect = state !== 'unavailable' && oauthAvailable
            const isOpening = pendingSlug === provider.slug && connect.isPending
            const docs = officialDocs(provider.docs_url)
            const status = state === 'connectable' && !oauthAvailable
              ? { label: '授权暂不可用', badge: 'border-border bg-surface-hover text-tertiary' }
              : providerStates[state]
            const actionLabel = state === 'pending' ? '授权' : state === 'authorized' ? '重新授权' : '连接'
            return (
              <li key={provider.id} className="min-w-0">
                <article aria-labelledby={`mcp-provider-${provider.id}-name`}
                  className="flex h-full min-w-0 flex-col rounded-xl border border-border bg-surface p-4">
                  <div className="flex items-start justify-between gap-3">
                    <div className="min-w-0">
                      <h3 id={`mcp-provider-${provider.id}-name`} className="text-[13px] font-semibold break-words text-primary">{provider.name}</h3>
                      {provider.description ? <p className="mt-1 text-xs leading-5 break-words text-tertiary">{provider.description}</p> : null}
                    </div>
                    <span className={cn('shrink-0 rounded-full border px-2 py-0.5 text-[11px] font-medium', status.badge)}>{status.label}</span>
                  </div>

                  <div className="mt-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-tertiary">
                    {docs ? (
                      <a href={docs} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-link hover:underline">
                        查看接入文档 <ArrowUpRight className="size-3" aria-hidden="true" />
                      </a>
                    ) : null}
                    {connection ? <span>{connection.enabled ? '已启用' : '未启用'}</span> : null}
                    {connection && connection.tools.length > 0 ? <span>{connection.tools.length} 个工具</span> : null}
                    {connection && connection.tools.length > 0 ? (
                      <span className={connection.permission === 'all' ? 'text-warning' : undefined}>{permissionLabel(connection)}</span>
                    ) : null}
                  </div>
                  {connection ? <p className="mt-2 truncate text-[11px] text-tertiary" title={connection.endpoint}>{connection.endpoint}</p> : null}

                  <div className="mt-auto flex flex-wrap items-center gap-1.5 pt-4">
                    {canConnect ? (
                      <Button size="sm" variant="outline" disabled={working || connectionsQuery.isPending} onClick={() => handleConnect(provider)}>
                        <PlugZap className="size-3.5" aria-hidden="true" />
                        {isOpening ? '打开中…' : actionLabel}
                      </Button>
                    ) : null}
                    {isAuthorized && connection ? (
                      <>
                        <Button size="sm" variant="ghost" disabled={working} onClick={() => runAction(() => refreshMCPConnection(connection.id), 'MCP 工具目录已刷新')}>
                          <RefreshCw className="size-3.5" aria-hidden="true" />
                          测试并刷新
                        </Button>
                        <Switch
                          ariaLabel={`启用 ${connection.name}`}
                          checked={connection.enabled}
                          disabled={working}
                          onChange={(enabled) => runAction(
                            () => saveMCPConnection({ enabled }, connection.id),
                            enabled ? 'MCP 连接已启用' : 'MCP 连接已停用',
                          )}
                        />
                      </>
                    ) : null}
                    {connection ? (
                      <Button size="sm" variant="ghost" className="ms-auto text-tertiary hover:text-primary" disabled={working} onClick={() => toggleManage(connection)}>
                        <Settings2 className="size-3.5" aria-hidden="true" />
                        {isManaged ? '收起' : '管理'}
                      </Button>
                    ) : null}
                  </div>
                </article>
              </li>
            )
          })}
        </ul>
      )}
    </SettingsSection>
  )
}
