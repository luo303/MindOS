import { apiRequest } from '@/api/client'
import { ApiError } from '@/api/errors'
import type { MCPConnection, MCPPermissionMode, MCPPolicy, MCPProvider, MCPTool } from '@/api/types'

const connectionsPath = '/mcp/connections'
const providersPath = '/mcp/providers'
export const mcpKeys = { all: ['mcp-connections'], providers: ['mcp-providers'] } as const
export type MCPConfiguration = { name: string; endpoint: string } & (
  | { auth_mode?: 'bearer'; bearer_token?: string }
  | { auth_mode: 'oauth'; oauth_client_id: string; oauth_client_secret?: string; oauth_issuer?: string }
)

export async function fetchMCPConnections(signal?: AbortSignal) {
  try {
    const result = await apiRequest<{ items: MCPConnection[]; oauth_available?: boolean }>(connectionsPath, { signal })
    if (!Array.isArray(result?.items)) throw new ApiError('无法读取 MCP 连接，请检查服务版本', { kind: 'malformed' })
    return { enabled: true, items: result.items, oauth_available: result.oauth_available === true }
  } catch (error) {
    if (error instanceof ApiError && (error.code === 'MCP_DISABLED' || error.status === 404)) {
      return { enabled: false, items: [], oauth_available: false }
    }
    throw error
  }
}

export async function fetchMCPProviders(signal?: AbortSignal) {
  try {
    const result = await apiRequest<{ items: MCPProvider[]; oauth_available?: boolean }>(providersPath, { signal })
    if (!Array.isArray(result?.items)) throw new ApiError('无法读取内置服务商，请检查服务版本', { kind: 'malformed' })
    return { enabled: true, items: result.items, oauth_available: result.oauth_available === true }
  } catch (error) {
    if (error instanceof ApiError && (error.code === 'MCP_DISABLED' || error.status === 404)) {
      return { enabled: false, items: [], oauth_available: false }
    }
    throw error
  }
}

export function connectMCPProvider(slug: string) {
  return apiRequest<{ connection: MCPConnection; authorization_url: string }>(`${providersPath}/${encodeURIComponent(slug)}/connect`, { method: 'POST', timeoutMs: 30_000 })
}

/** connect 返回完整连接；回调只需确认目标账号内的内置连接获得了新版本。 */
export async function completeProviderOAuthReturn(target: {
  id: number
  version?: number
  provider?: number | null
}): Promise<MCPConnection> {
  const result = await fetchMCPConnections()
  if (!result.enabled) throw new ApiError('MCP 不可用，无法确认授权结果', { kind: 'malformed' })
  const connection = result.items.find((item) =>
    item.id === target.id && typeof item.provider === 'number' &&
    (target.provider === undefined || item.provider === target.provider),
  )
  if (!connection || connection.oauth_status !== 'authorized' ||
    (target.version !== undefined && connection.version <= target.version) || connection.enabled) {
    throw new ApiError('本次授权尚未生效', { kind: 'malformed' })
  }
  return connection
}

type MCPConnectionPatch = MCPConfiguration | { enabled: boolean } | { name: string }

export function saveMCPConnection(input: MCPConfiguration): Promise<MCPConnection>
export function saveMCPConnection(input: MCPConnectionPatch, id: number): Promise<MCPConnection>
export function saveMCPConnection(input: MCPConnectionPatch, id?: number) {
  return apiRequest<MCPConnection>(id ? `${connectionsPath}/${id}` : connectionsPath, { method: id ? 'PATCH' : 'POST', body: input })
}

export function deleteMCPConnection(id: number) {
  return apiRequest<{ id: number }>(`${connectionsPath}/${id}`, { method: 'DELETE' })
}

export function startMCPOAuth(id: number) {
	return apiRequest<{ authorization_url: string }>(`${connectionsPath}/${id}/oauth/start`, { method: 'POST', timeoutMs: 30_000 })
}

export function revokeMCPOAuth(id: number) {
  return apiRequest<MCPConnection>(`${connectionsPath}/${id}/oauth`, { method: 'DELETE' })
}

export function refreshMCPConnection(id: number) {
	return apiRequest<MCPConnection>(`${connectionsPath}/${id}/refresh`, { method: 'POST', timeoutMs: 30_000 })
}

export function setMCPPolicy(connectionId: number, tool: MCPTool, policy: MCPPolicy) {
  return apiRequest<MCPTool>(`${connectionsPath}/${connectionId}/tools/${tool.id}`, {
    method: 'PATCH', body: { version: tool.version, policy },
  })
}

export function setMCPPermission(connectionId: number, mode: MCPPermissionMode) {
  return apiRequest<MCPConnection>(`${connectionsPath}/${connectionId}/permission`, {
    method: 'PUT', body: { mode },
  })
}
