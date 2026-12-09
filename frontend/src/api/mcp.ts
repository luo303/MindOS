import { apiRequest } from '@/api/client'
import { ApiError } from '@/api/errors'
import type { MCPConnection, MCPPolicy, MCPTool } from '@/api/types'

const connectionsPath = '/mcp/connections'
export const mcpKeys = { all: ['mcp-connections'] as const }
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

export function saveMCPConnection(input: MCPConfiguration | { enabled: boolean }, id?: number) {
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
