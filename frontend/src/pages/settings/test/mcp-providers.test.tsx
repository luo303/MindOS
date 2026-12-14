import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { MCPConnection, MCPProvider } from '@/api/types'
import { envelope, jsonResponse } from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

const github: MCPProvider = {
  id: 1, slug: 'github', name: 'GitHub', description: '读取仓库与 Issue。',
  docs_url: 'https://docs.github.com/', auth_mode: 'oauth', enabled: true, configured: true,
}
const notion: MCPProvider = {
  ...github, id: 2, slug: 'notion', name: 'Notion', docs_url: 'https://developers.notion.com/', configured: false,
}
const gitlab: MCPProvider = {
  ...github, id: 3, slug: 'gitlab', name: 'GitLab', docs_url: 'https://docs.gitlab.com/',
}
const asana: MCPProvider = {
  ...github, id: 4, slug: 'asana', name: 'Asana', docs_url: 'https://docs.example.test/', enabled: false,
}

function connectionFor(provider: MCPProvider, overrides: Partial<MCPConnection> = {}): MCPConnection {
  return {
    id: provider.id + 10, provider: provider.id, name: provider.name, endpoint: 'https://tools.example.test/mcp',
    enabled: false, version: 1, auth_mode: 'oauth', oauth_status: 'needs_authorization', has_bearer_token: false,
    tools: [], ...overrides,
  }
}

function setupCatalog({
  providers = [github, notion, gitlab, asana],
  connections = [] as MCPConnection[],
  oauthAvailable = true,
  refreshFails = false,
} = {}) {
  const authorizationUrl = 'https://github.com/login/oauth/authorize?state=fixture'
  const pending = connectionFor(github)
  const calls = vi.fn<(method: string, path: string, body: unknown) => void>()
  const assign = vi.fn()
  vi.stubGlobal('location', { assign })
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    const path = url.replace('/api/v1', '')
    const method = init?.method ?? 'GET'
    if (path === '/mcp/connections' && method === 'GET') {
      return jsonResponse(envelope({ items: connections, oauth_available: oauthAvailable }))
    }
    if (path === '/mcp/providers' && method === 'GET') {
      return jsonResponse(envelope({ items: providers, oauth_available: oauthAvailable }))
    }
    if (method !== 'GET') calls(method, path, init?.body ? JSON.parse(String(init.body)) as unknown : undefined)
    if (path === '/mcp/providers/github/connect' && method === 'POST') {
      return jsonResponse(envelope({ connection: pending, authorization_url: authorizationUrl }))
    }
    const target = connections.find((connection) => path === `/mcp/connections/${connection.id}` || path === `/mcp/connections/${connection.id}/refresh`)
    if (target && path.endsWith('/refresh') && method === 'POST') {
      if (refreshFails) return jsonResponse({ code: 'MCP_UPSTREAM_UNAVAILABLE', message: '暂时无法读取工具', request_id: 'fixture-diagnostic' }, 502)
      return jsonResponse(envelope(target))
    }
    if (target && method === 'PATCH') {
      const update = JSON.parse(String(init?.body)) as Partial<MCPConnection>
      const saved = { ...target, ...update }
      connections = connections.map((connection) => connection.id === target.id ? saved : connection)
      return jsonResponse(envelope(saved))
    }
    throw new Error(`unexpected request: ${method} ${path}`)
  }))
  return {
    calls, assign, pending, authorizationUrl,
    setConnections: (items: MCPConnection[]) => { connections = items },
  }
}

async function providerCard(name: string) {
  return await screen.findByRole('article', { name })
}

const customSection = () => within(screen.getByRole('region', { name: '自定义连接' }))

afterEach(() => {
  vi.unstubAllGlobals()
  sessionStorage.clear()
})

describe('内置 MCP 服务', () => {
  it('用卡片展示服务商，内置连接默认不进入自定义列表，管理时按需展开', async () => {
    const user = userEvent.setup()
    const authorized = connectionFor(gitlab, { name: '改名后的项目连接', oauth_status: 'authorized' })
    const pending = connectionFor(github)
    const custom = connectionFor(notion, { provider: null, oauth_status: 'authorized' })
    const { calls } = setupCatalog({ connections: [authorized, pending, custom] })
    const { router } = renderApp('/settings/mcp')

    const list = await screen.findByRole('list', { name: '内置 MCP 服务商' })
    expect(within(list).getAllByRole('article')).toHaveLength(4)

    const githubCard = within(await providerCard('GitHub'))
    expect(githubCard.getByText('待授权')).toBeInTheDocument()
    expect(githubCard.getByRole('button', { name: '授权' })).toBeEnabled()

    const gitlabCard = within(await providerCard('GitLab'))
    expect(gitlabCard.getByText('已授权')).toBeInTheDocument()
    expect(gitlabCard.getByRole('button', { name: '重新授权' })).toBeEnabled()
    expect(gitlabCard.getByRole('button', { name: '测试并刷新' })).toBeEnabled()
    expect(gitlabCard.getByRole('switch', { name: `启用 ${authorized.name}` })).not.toBeChecked()

    const notionCard = within(await providerCard('Notion'))
    expect(notionCard.getByText('部署方未配置')).toBeInTheDocument()
    expect(notionCard.queryByRole('button')).not.toBeInTheDocument()
    expect(notionCard.getByRole('link', { name: '查看接入文档' })).toHaveAttribute('href', notion.docs_url)

    const asanaCard = within(await providerCard('Asana'))
    expect(asanaCard.getByText('部署方未配置')).toBeInTheDocument()
    expect(asanaCard.queryByRole('button')).not.toBeInTheDocument()
    expect(asanaCard.getByRole('link', { name: '查看接入文档' })).toHaveAttribute('href', asana.docs_url)

    // 自定义连接仍在下方；已授权的 GitLab 内置连接默认不重复出现。
    expect(customSection().getByText('Notion')).toBeInTheDocument()
    expect(customSection().queryByText(authorized.name)).not.toBeInTheDocument()
    expect(document.getElementById(`mcp-connection-${authorized.id}`)).not.toBeInTheDocument()

    await user.click(gitlabCard.getByRole('button', { name: '管理' }))
    expect(router.state.location.search).toBe(`?mcp_manage=${authorized.id}`)
    expect(await screen.findByText(authorized.name)).toBeInTheDocument()
    expect(document.getElementById(`mcp-connection-${authorized.id}`)).toHaveTextContent(authorized.name)
    expect(gitlabCard.getByRole('button', { name: '收起' })).toBeInTheDocument()

    await user.click(gitlabCard.getByRole('button', { name: '收起' }))
    await waitFor(() => expect(document.getElementById(`mcp-connection-${authorized.id}`)).not.toBeInTheDocument())
    expect(router.state.location.search).toBe('')
    expect(calls).not.toHaveBeenCalled()
  })

  it('部署没有 OAuth 回调时不提供连接入口', async () => {
    setupCatalog({ providers: [github], oauthAvailable: false })
    renderApp('/settings/mcp')
    const card = within(await providerCard('GitHub'))
    expect(card.getByText('授权暂不可用')).toBeInTheDocument()
    expect(card.queryByRole('button', { name: '连接' })).not.toBeInTheDocument()
  })

  it.each([false, true])('只收口发起授权的连接，刷新失败=%s', async (refreshFails) => {
    const user = userEvent.setup()
    const fixture = setupCatalog({ refreshFails })
    const first = renderApp('/settings/mcp')
    await user.click(within(await providerCard('GitHub')).getByRole('button', { name: '连接' }))
    await waitFor(() => expect(fixture.assign).toHaveBeenCalledTimes(1))
    expect(fixture.assign).toHaveBeenCalledExactlyOnceWith(fixture.authorizationUrl)
    expect(fixture.calls).toHaveBeenCalledExactlyOnceWith('POST', '/mcp/providers/github/connect', undefined)
    first.unmount()

    const authorized: MCPConnection = { ...fixture.pending, version: 2, oauth_status: 'authorized' }
    fixture.setConnections([authorized, connectionFor(gitlab, { oauth_status: 'authorized' })])
    const { router } = renderApp(`/settings/mcp?mcp_oauth=authorized&mcp_connection_id=${authorized.id}&keep=1`)
    const title = refreshFails ? /测试并刷新/ : 'MCP 服务商已就绪'
    if (refreshFails) {
      expect(await screen.findByRole('alert')).toHaveTextContent(title)
      expect(screen.getByRole('alert')).not.toHaveTextContent('fixture-diagnostic')
    } else {
      expect(await screen.findByText(title)).toBeInTheDocument()
    }

    const githubCard = within(await providerCard('GitHub'))
    const target = githubCard.getByRole('switch', { name: '启用 GitHub' })
    if (refreshFails) expect(target).not.toBeChecked()
    else await waitFor(() => expect(target).toBeChecked())
    expect(within(await providerCard('GitLab')).getByRole('switch', { name: '启用 GitLab' })).not.toBeChecked()
    expect(await providerCard('GitHub')).toHaveTextContent('已授权')
    expect(document.getElementById(`mcp-connection-${authorized.id}`)).not.toBeInTheDocument()
    expect(router.state.location.search).toBe('?keep=1')

    const expected: unknown[][] = [
      ['POST', '/mcp/providers/github/connect', undefined],
      ['POST', `/mcp/connections/${authorized.id}/refresh`, undefined],
    ]
    if (!refreshFails) expected.push(['PATCH', `/mcp/connections/${authorized.id}`, { enabled: true }])
    expect(fixture.calls.mock.calls).toEqual(expected)
  })

  it('没有本标签页发起的授权时，回调参数不会触发刷新或启用', async () => {
    const authorized = connectionFor(github, { oauth_status: 'authorized', version: 2 })
    const { calls } = setupCatalog({ connections: [authorized] })
    const { router } = renderApp(`/settings/mcp?mcp_oauth=authorized&mcp_connection_id=${authorized.id}`)
    const card = within(await providerCard('GitHub'))
    expect(card.getByRole('switch', { name: '启用 GitHub' })).not.toBeChecked()
    await waitFor(() => expect(router.state.location.search).toBe(''))
    expect(calls).not.toHaveBeenCalled()
  })

  it('编辑内置连接只保存名称，不提交固定配置', async () => {
    const user = userEvent.setup()
    const existing = connectionFor(github, { oauth_status: 'authorized' })
    const { calls } = setupCatalog({ connections: [existing] })
    renderApp('/settings/mcp')
    const card = within(await providerCard('GitHub'))
    await user.click(card.getByRole('button', { name: '管理' }))
    await user.click(await customSection().findByRole('button', { name: '编辑' }))
    const dialog = within(screen.getByRole('dialog', { name: '编辑 MCP 连接' }))
    const name = dialog.getByLabelText('连接名称')
    expect(dialog.getByText(existing.endpoint)).toBeInTheDocument()
    expect(dialog.getAllByRole('textbox')).toEqual([name])
    expect(dialog.queryByRole('group', { name: '认证方式' })).not.toBeInTheDocument()
    expect(dialog.queryByLabelText('客户端秘密（可选）')).not.toBeInTheDocument()
    await user.clear(name)
    await user.type(name, '我的仓库')
    await user.click(dialog.getByRole('button', { name: '保存连接' }))
    expect(calls).toHaveBeenCalledExactlyOnceWith('PATCH', `/mcp/connections/${existing.id}`, { name: '我的仓库' })
  })
})
