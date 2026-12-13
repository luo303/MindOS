import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowUpRight, ExternalLink, PlugZap } from 'lucide-react'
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

import { SettingsPanel } from './settings-layout'

type ProviderState = 'unavailable' | 'connectable' | 'pending' | 'authorized'
type ConnectAttempt = { id: number; version: number }

function providerState(provider: MCPProvider, connection?: MCPConnection): ProviderState {
  if (!provider.enabled || !provider.configured) return 'unavailable'
  if (!connection) return 'connectable'
  return connection.oauth_status === 'authorized' ? 'authorized' : 'pending'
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

const stateInfo = {
  unavailable: { label: '部署方未配置', className: 'text-tertiary' },
  connectable: { label: '可连接', className: 'text-secondary' },
  pending: { label: '待授权', className: 'text-warning' },
  authorized: { label: '已授权', className: 'text-success' },
} as const

/** 内置服务商表格：所有状态来自服务端，回调只收口本标签页发起的那次授权。 */
export function MCPProvidersCard() {
  const providersQuery = useQuery({ queryKey: mcpKeys.providers, queryFn: ({ signal }) => fetchMCPProviders(signal) })
  const connectionsQuery = useQuery({ queryKey: mcpKeys.all, queryFn: ({ signal }) => fetchMCPConnections(signal) })
  const queryClient = useQueryClient()
  const notify = useToast()
  const [params, setParams] = useSearchParams()
  const [pendingSlug, setPendingSlug] = useState<string | null>(null)
  const callback = params.get('mcp_oauth')
  const callbackId = Number(params.get('mcp_connection_id'))
  const connections = connectionsQuery.data?.items ?? []
  const providers = providersQuery.data?.items ?? []
  const oauthAvailable = connectionsQuery.data?.oauth_available === true && providersQuery.data?.oauth_available === true
  const enabled = connectionsQuery.data?.enabled === true && providersQuery.data?.enabled === true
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
  const finalize = useMutation({
    mutationFn: async (attempt: ConnectAttempt) => {
      // 回调 ID 只作定位；从账号自己的连接列表确认这次授权真的产出新版本。
      const connection = await completeProviderOAuthReturn(attempt)
      if (connection.tools.length === 0) await refreshMCPConnection(connection.id)
      await saveMCPConnection({ enabled: true }, connection.id)
    },
    onSuccess: () => notify('MCP 服务商已就绪'),
    onError: (error) => notify(`未能自动启用 MCP：${describeError(error)}；可在下方连接中点「测试并刷新」`, 'error'),
    onSettled: () => queryClient.invalidateQueries({ queryKey: mcpKeys.all }),
  })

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

  return (
    <SettingsPanel aria-busy={providersQuery.isPending || connectionsQuery.isPending} aria-label="内置服务">
      {providersQuery.error || connectionsQuery.error ? (
        <div role="alert" className="flex flex-wrap items-center justify-between gap-3 px-4 py-5">
          <p className="min-w-0 text-xs break-words text-danger">{describeError(providersQuery.error ?? connectionsQuery.error)}</p>
          <Button size="sm" variant="outline" disabled={providersQuery.isFetching || connectionsQuery.isFetching}
            onClick={() => { void providersQuery.refetch(); void connectionsQuery.refetch() }}>重试</Button>
        </div>
      ) : !enabled || providers.length === 0 ? (
        <p className="px-4 py-6 text-xs text-tertiary">此部署未启用内置 MCP 服务商。</p>
      ) : (
        <table className="w-full table-fixed border-collapse text-left">
          <caption className="sr-only">内置 MCP 服务商</caption>
          <thead>
            <tr className="border-b border-border text-[11px] text-tertiary">
              <th scope="col" className="w-1/2 px-4 py-2 font-medium">服务商</th>
              <th scope="col" className="w-1/5 px-4 py-2 font-medium">状态</th>
              <th scope="col" className="w-[30%] px-4 py-2 text-end font-medium">操作</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-border">
            {providers.map((provider) => {
              const connection = byProvider.get(provider.id)
              const state = providerState(provider, connection)
              const label = state === 'pending' ? '授权' : state === 'authorized' ? '重新授权' : '连接'
              const isOpening = pendingSlug === provider.slug && connect.isPending
              const docs = officialDocs(provider.docs_url)
              return (
                <tr key={provider.id} className="align-top">
                  <th scope="row" className="px-4 py-3 text-start">
                    <span className="block text-[13px] font-medium break-words text-primary">{provider.name}</span>
                    {provider.description ? <span className="mt-0.5 block text-xs leading-5 text-tertiary break-words">{provider.description}</span> : null}
                    {docs ? (
                      <a href={docs} target="_blank" rel="noopener noreferrer"
                        className="mt-1 inline-flex items-center gap-1 text-[11px] text-link hover:underline">
                        查看接入文档 <ArrowUpRight className="size-3" aria-hidden="true" />
                      </a>
                    ) : null}
                  </th>
                  <td className="px-4 py-3">
                    <span className={cn('text-xs', stateInfo[state].className)}>{stateInfo[state].label}</span>
                  </td>
                  <td className="px-4 py-3">
                    <div className="flex flex-wrap justify-end gap-1.5">
                      {state === 'unavailable' || !oauthAvailable ? null : (
                        <Button size="sm" variant="outline" disabled={connect.isPending} onClick={() => handleConnect(provider)}>
                          <PlugZap className="size-3.5" aria-hidden="true" />
                          {isOpening ? '正在连接…' : label}
                        </Button>
                      )}
                      {connection ? (
                        <a href={`#mcp-connection-${connection.id}`}
                          className="inline-flex h-8 items-center justify-center gap-1.5 rounded-md px-3 text-xs font-medium text-secondary hover:bg-surface-hover hover:text-primary focus-visible:ring-2 focus-visible:ring-accent/50">
                          管理 <ExternalLink className="size-3" aria-hidden="true" />
                        </a>
                      ) : null}
                    </div>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      )}
    </SettingsPanel>
  )
}
