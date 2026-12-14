import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { MCPConnection } from '@/api/types'
import { envelope, jsonResponse, chatModelFixture, settingsFixture, systemStatusFixture } from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

afterEach(() => {
  vi.unstubAllGlobals()
})

/** 为设置子页的独立查询提供默认响应。 */
function stubSuccessFetch(getModels = () => [chatModelFixture()]) {
  const fetchMock = vi.fn(async (input: string) => {
    if (input.endsWith('/system/status')) {
      return jsonResponse(envelope(systemStatusFixture()))
    }
    if (input.endsWith('/settings')) {
      return jsonResponse(envelope(settingsFixture()))
    }
    if (input.endsWith('/chat-models')) {
      return jsonResponse(envelope({ items: getModels() }))
    }
    if (input.endsWith('/mcp/providers')) {
      return jsonResponse({ code: 'MCP_DISABLED', message: '此部署未启用 MCP' }, 503)
    }
    if (input.endsWith('/mcp/connections')) {
      return jsonResponse({ code: 'MCP_DISABLED', message: '此部署未启用 MCP' }, 503)
    }
    throw new Error(`unexpected url: ${input}`)
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

describe('设置区导航', () => {
  it('访问 /settings 重定向到对话模型，只加载本页数据', async () => {
    const fetchMock = stubSuccessFetch()
    const { router } = renderApp('/settings')

    expect(await screen.findByText('讯飞 Spark')).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/settings/models')
    expect(screen.getByRole('heading', { name: '对话模型' })).toBeInTheDocument()

    const sidebar = document.querySelector('.module-sidebar')
    expect(sidebar).not.toBeNull()
    expect(sidebar!.querySelector('a[aria-current="page"]')).toHaveTextContent('对话模型')

    // 子页只发自己的请求：系统状态与运行配置的接口没有被顺带调用。
    expect(fetchMock.mock.calls.some(([url]) => String(url).endsWith('/system/status'))).toBe(false)
    expect(fetchMock.mock.calls.some(([url]) => String(url).endsWith('/settings'))).toBe(false)
  })

  it('左侧导航切换子页面，高亮同步且前进后退可还原', async () => {
    stubSuccessFetch()
    const user = userEvent.setup()
    const { router } = renderApp('/settings/models')
    expect(await screen.findByText('讯飞 Spark')).toBeInTheDocument()

    const sidebar = document.querySelector('.module-sidebar') as HTMLElement
    await user.click(within(sidebar).getByRole('link', { name: '系统状态' }))
    expect(await screen.findByText('PostgreSQL')).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/settings/status')
    expect(sidebar.querySelector('a[aria-current="page"]')).toHaveTextContent('系统状态')

    await act(async () => {
      await router.navigate(-1)
    })
    expect(await screen.findByText('讯飞 Spark')).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/settings/models')

    await act(async () => {
      await router.navigate(1)
    })
    expect(await screen.findByText('PostgreSQL')).toBeInTheDocument()
  })

  it('窄屏顶部标签提供与侧栏一致的四个入口', async () => {
    stubSuccessFetch()
    const user = userEvent.setup()
    const { router } = renderApp('/settings/models')

    const tabs = screen.getByRole('navigation', { name: '设置分类' })
    // 宽屏由模块侧栏承担，这排标签只在窄屏出现。
    expect(tabs).toHaveClass('md:hidden')
    expect(within(tabs).getByRole('link', { name: '对话模型' })).toHaveAttribute('href', '/settings/models')
    expect(within(tabs).getByRole('link', { name: 'MCP 连接' })).toHaveAttribute('href', '/settings/mcp')
    expect(within(tabs).getByRole('link', { name: '系统状态' })).toHaveAttribute('href', '/settings/status')
    expect(within(tabs).getByRole('link', { name: '运行配置' })).toHaveAttribute('href', '/settings/runtime')

    await user.click(within(tabs).getByRole('link', { name: '运行配置' }))
    expect(router.state.location.pathname).toBe('/settings/runtime')
    expect(await screen.findByText('128,000 tokens')).toBeInTheDocument()
  })

  it('旧 OAuth 回调地址带着 mcp_oauth 落到 MCP 子页', async () => {
    stubSuccessFetch()
    const { router } = renderApp('/settings?mcp_oauth=authorized')

    expect(await screen.findByText('MCP 授权成功')).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/settings/mcp')
  })
})

describe('对话模型子页', () => {
  it('设置页不再提供 GitHub 账号绑定', async () => {
    const fetchMock = stubSuccessFetch()
    renderApp('/settings/models')

    await screen.findByText('讯飞 Spark')
    expect(fetchMock.mock.calls.some(([url]) => url.includes('/auth/github'))).toBe(false)
    expect(screen.queryByRole('button', { name: '绑定 GitHub' })).not.toBeInTheDocument()
  })

  it('在独立弹框新增与编辑模型，关闭后恢复触发按钮焦点', async () => {
    const user = userEvent.setup()
    const model = chatModelFixture()
    stubSuccessFetch(() => [model])
    const { container } = renderApp('/settings/models')

    const add = await screen.findByRole('button', { name: '添加模型' })
    await user.click(add)
    const createDialog = screen.getByRole('dialog', { name: '新增对话模型' })
    expect(container).not.toContainElement(createDialog)
    expect(within(createDialog).getByLabelText('名称（唯一）')).toHaveFocus()
    await user.keyboard('{Escape}')
    expect(createDialog).not.toBeInTheDocument()
    expect(add).toHaveFocus()

    const edit = await screen.findByRole('button', { name: '编辑' })
    await user.click(edit)
    const editDialog = screen.getByRole('dialog', { name: `编辑：${model.name}` })
    expect(container).not.toContainElement(editDialog)
    expect(within(editDialog).getByLabelText('名称（唯一）')).toHaveValue(model.name)
    expect(within(editDialog).getByLabelText('API Key')).toHaveValue('')
    await user.click(within(editDialog).getByRole('button', { name: '取消' }))
    expect(editDialog).not.toBeInTheDocument()
    expect(edit).toHaveFocus()
  })

  it('对话模型测试成功时用可关闭的提示，不在模型列表里留下结果', async () => {
    const user = userEvent.setup()
    const get = stubSuccessFetch().getMockImplementation()
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.endsWith('/test')) {
        return jsonResponse(envelope({ ok: true, model: 'spark', latency_ms: 23, reply: 'OK' }))
      }
      return get?.(url)
    }))
    renderApp('/settings/models')

    await user.click(await screen.findByRole('button', { name: '测试' }))
    const notifications = await screen.findByRole('region', { name: '工作区通知' })
    // 通知是覆盖在页面上的浮层：导航仍在，模型列表也不会被提示条挤占。
    expect(screen.getByRole('navigation', { name: '主导航' })).toBeInTheDocument()
    const toast = within(notifications).getByRole('status')
    expect(toast).toHaveTextContent('操作成功')
    expect(toast).toHaveTextContent('连通 · spark · 23 ms')
    await user.click(within(toast).getByRole('button', { name: '关闭提示' }))
    expect(screen.queryByText(/连通 · spark/)).not.toBeInTheDocument()
  })

  it('选择另一个模型时，确认弹框删除新的目标', async () => {
    const user = userEvent.setup()
    const primary = chatModelFixture()
    const target = chatModelFixture({ id: primary.id + 1, name: '试用模型', is_default: false })
    let models = [primary, target]
    const get = stubSuccessFetch(() => models).getMockImplementation()
    const remove = vi.fn((url: string) => {
      const id = Number(url.split('/').at(-1))
      models = models.filter((model) => model.id !== id)
      return jsonResponse(envelope({ id }))
    })
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      return init?.method === 'DELETE' ? remove(url) : get?.(url)
    }))
    renderApp('/settings/models')

    await user.click(await screen.findByRole('button', { name: `删除 ${primary.name}` }))
    const first = screen.getByRole('dialog', { name: '删除对话模型' })
    expect(first).toHaveTextContent(primary.name)
    await user.click(within(first).getByRole('button', { name: '取消' }))
    expect(remove).not.toHaveBeenCalled()

    const row = screen.getByRole('button', { name: `删除 ${target.name}` })
    await user.click(row)
    const dialog = screen.getByRole('dialog', { name: '删除对话模型' })
    expect(dialog).toHaveTextContent(target.name)
    await user.click(within(dialog).getByRole('button', { name: '确认删除' }))

    await waitFor(() => expect(row).not.toBeInTheDocument())
    expect(remove).toHaveBeenCalledExactlyOnceWith(`/api/v1/chat-models/${target.id}`)
    expect(screen.getByRole('button', { name: `删除 ${primary.name}` })).toBeVisible()
  })
})

describe('MCP 子页', () => {
  it('保存 OAuth 客户端时仅在填写秘密后要求 Issuer，编辑时留空保留秘密', async () => {
    const user = userEvent.setup()
    const fallback = stubSuccessFetch().getMockImplementation()
    const save = vi.fn()
    const settings = { name: '团队服务', endpoint: 'https://tools.example.net/mcp', auth_mode: 'oauth', oauth_client_id: 'team-app' }
    let connection: MCPConnection | undefined
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('/mcp/connections') && init?.method === 'GET') {
        return jsonResponse(envelope({ items: connection ? [connection] : [], oauth_available: true }))
      }
      if (url.endsWith('/mcp/connections') || url.endsWith('/mcp/connections/3')) {
        const input = JSON.parse(String(init?.body))
        save(input)
        connection = { ...settings, auth_mode: 'oauth', id: 3, enabled: false, version: 1, tools: [],
          has_bearer_token: false, oauth_status: 'needs_authorization', oauth_has_client_secret: true,
          oauth_issuer: 'https://identity.example.net' }
        return jsonResponse(envelope(connection))
      }
      return fallback?.(url)
    }))

    renderApp('/settings/mcp')
    await user.click(await screen.findByRole('button', { name: '添加连接' }))
    const dialog = within(screen.getByRole('dialog', { name: '添加 MCP 连接' }))
    await user.click(dialog.getByRole('button', { name: 'OAuth' }))
    await user.type(dialog.getByLabelText('连接名称'), settings.name)
    await user.type(dialog.getByLabelText('公网 HTTPS MCP 端点'), settings.endpoint)
    await user.type(dialog.getByLabelText('客户端 ID'), settings.oauth_client_id)
    const issuer = dialog.getByLabelText('授权服务 Issuer')
    expect(issuer).not.toBeRequired()
    expect(dialog.queryByLabelText('Bearer 令牌（可选）')).not.toBeInTheDocument()
    await user.type(dialog.getByLabelText('客户端秘密（可选）'), 'client-secret-fixture')
    expect(issuer).toBeRequired()
    await user.click(dialog.getByRole('button', { name: '保存连接' }))
    expect(save).not.toHaveBeenCalled()
    await user.type(issuer, 'https://identity.example.net')
    await user.click(dialog.getByRole('button', { name: '保存连接' }))
    expect(save).toHaveBeenCalledExactlyOnceWith({ ...settings, oauth_client_secret: 'client-secret-fixture',
      oauth_issuer: 'https://identity.example.net' })

    const mcp = within(screen.getByRole('region', { name: '自定义连接' }))
    const edit = await mcp.findByRole('button', { name: '编辑' })
    await waitFor(() => expect(edit).toBeEnabled())
    expect(mcp.getByText('https://identity.example.net')).toBeInTheDocument()
    await user.click(edit)
    const editor = within(screen.getByRole('dialog', { name: '编辑 MCP 连接' }))
    expect(editor.getByLabelText('授权服务 Issuer')).toHaveValue('https://identity.example.net')
    expect(editor.getByLabelText('授权服务 Issuer')).toBeRequired()
    expect(editor.getByLabelText('客户端秘密（可选）')).toHaveValue('')
    await user.click(editor.getByRole('button', { name: '保存连接' }))
    expect(save).toHaveBeenNthCalledWith(2, { ...settings, oauth_issuer: 'https://identity.example.net' })
  })

  it('OAuth 连接授权后开放刷新、对话与工具授权，撤销后重新要求授权', async () => {
    const user = userEvent.setup()
    const assign = vi.fn()
    vi.stubGlobal('location', { assign })
    const fallback = stubSuccessFetch().getMockImplementation()
    const authorizationUrl = 'https://identity.example.net/authorize'
    const revoke = vi.fn()
    const tool: MCPConnection['tools'][number] = { id: 7, version: 1, name: 'search', description: '',
      policy: 'approval_required', trusted_read_allowed: true }
    let connection: MCPConnection = { id: 3, name: '团队服务', endpoint: 'https://tools.example.net/mcp',
      auth_mode: 'oauth', enabled: false, version: 1, has_bearer_token: false, tools: [], oauth_status: 'needs_authorization' }
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('/mcp/connections/3/oauth/start') && init?.method === 'POST') {
        connection = { ...connection, oauth_status: 'authorized', tools: [tool] }
        return jsonResponse(envelope({ authorization_url: authorizationUrl }))
      }
      if (url.endsWith('/mcp/connections/3/oauth') && init?.method === 'DELETE') {
        revoke()
        connection = { ...connection, oauth_status: 'needs_authorization', enabled: false, tools: [] }
        return jsonResponse(envelope(connection))
      }
      if (url.endsWith('/mcp/connections')) return jsonResponse(envelope({ items: [connection], oauth_available: true }))
      return fallback?.(url)
    }))

    const first = renderApp('/settings/mcp?mcp_oauth=failed')
    let mcp = within(screen.getByRole('region', { name: '自定义连接' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('MCP 授权失败')
    const authorize = await mcp.findByRole('button', { name: '授权' })
    expect(mcp.getByText('待授权')).toBeInTheDocument()
    expect(mcp.getByRole('button', { name: '删除' })).toBeEnabled()
    expect(mcp.queryByRole('switch', { name: '启用 团队服务' })).not.toBeInTheDocument()
    expect(mcp.queryByRole('button', { name: '测试并刷新' })).not.toBeInTheDocument()
    await user.click(authorize)
    expect(assign).toHaveBeenCalledExactlyOnceWith(authorizationUrl)
    first.unmount()

    renderApp('/settings/mcp?mcp_oauth=authorized')
    mcp = within(screen.getByRole('region', { name: '自定义连接' }))
    expect(await screen.findByText('MCP 授权成功')).toBeInTheDocument()
    expect(await mcp.findByRole('button', { name: '重新授权' })).toBeEnabled()
    expect(mcp.getByRole('button', { name: '测试并刷新' })).toBeEnabled()
    expect(mcp.getByRole('switch', { name: '启用 团队服务' })).toBeEnabled()
    // 授权后拿到了工具，但列表仍默认折叠，要点「1 个工具」才展开。
    await user.click(await mcp.findByRole('button', { name: /1 个工具/ }))
    expect(mcp.getByRole('combobox', { name: 'search 的授权方式' })).toHaveTextContent('每次审批')
    await user.click(mcp.getByRole('button', { name: '解除授权' }))
    const confirm = within(screen.getByRole('dialog', { name: '解除 MCP 授权' }))
    await user.click(confirm.getByRole('button', { name: '确认解除' }))
    expect(revoke).toHaveBeenCalledTimes(1)
    expect(await mcp.findByRole('button', { name: '授权' })).toBeEnabled()
    expect(mcp.queryByRole('button', { name: /1 个工具/ })).not.toBeInTheDocument()
  })

  it('公开 OAuth 客户端可省略秘密和 Issuer', async () => {
    const user = userEvent.setup()
    const fallback = stubSuccessFetch().getMockImplementation()
    const save = vi.fn()
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      if (!url.endsWith('/mcp/connections')) return fallback?.(url)
      if (init?.method === 'POST') {
        save(JSON.parse(String(init.body)))
        return jsonResponse(envelope({ id: 3 }))
      }
      return jsonResponse(envelope({ items: [], oauth_available: true }))
    }))

    renderApp('/settings/mcp')
    await user.click(await screen.findByRole('button', { name: '添加连接' }))
    const dialog = within(screen.getByRole('dialog', { name: '添加 MCP 连接' }))
    await user.click(dialog.getByRole('button', { name: 'OAuth' }))
    await user.type(dialog.getByLabelText('连接名称'), '团队服务')
    await user.type(dialog.getByLabelText('公网 HTTPS MCP 端点'), 'https://tools.example.net/mcp')
    await user.type(dialog.getByLabelText('客户端 ID'), 'public-app')
    await user.click(dialog.getByRole('button', { name: '保存连接' }))

    expect(save).toHaveBeenCalledExactlyOnceWith({ name: '团队服务', endpoint: 'https://tools.example.net/mcp',
      auth_mode: 'oauth', oauth_client_id: 'public-app' })
  })

  it('从对应连接启停服务，展开工具说明后仍需确认只读授权', async () => {
    const user = userEvent.setup()
    const original = stubSuccessFetch().getMockImplementation()
    let connection: MCPConnection = {
      id: 3, name: '文档服务', endpoint: 'https://example.net/mcp', enabled: false, version: 1,
      has_bearer_token: true, tools: [{ id: 7, name: 'search', description: '搜索已发布的文档',
        policy: 'disabled', version: 2, trusted_read_allowed: true }],
    }
    const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('/mcp/connections/3') && init?.method === 'PATCH') {
        const { enabled } = JSON.parse(String(init.body))
        connection = { ...connection, enabled }
        return jsonResponse(envelope(connection))
      }
      if (url.endsWith('/mcp/connections')) return jsonResponse(envelope({ items: [connection] }))
      return original?.(url)
    })
    vi.stubGlobal('fetch', fetchMock)
    renderApp('/settings/mcp')

    const toggle = await screen.findByRole('switch', { name: '启用 文档服务' })
    expect(toggle).not.toBeChecked()
    await user.click(toggle)
    await waitFor(() => expect(toggle).toBeChecked())
    await user.click(toggle)
    await waitFor(() => expect(toggle).not.toBeChecked())

    // 工具列表默认折叠：先确认看不到工具，再点「1 个工具」展开。
    expect(screen.queryByRole('combobox', { name: 'search 的授权方式' })).not.toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: /1 个工具/ }))
    expect(await screen.findByRole('combobox', { name: 'search 的授权方式' })).toBeInTheDocument()

    const description = screen.getByText('搜索已发布的文档')
    expect(description).not.toBeVisible()
    await user.click(screen.getByText('search', { exact: true }))
    expect(description).toBeVisible()

    // 自绘下拉：打开列表后选择"信任为只读"，必须先经过确认。
    const policy = screen.getByRole('combobox', { name: 'search 的授权方式' })
    await user.click(policy)
    await user.click(screen.getByRole('option', { name: /信任为只读/ }))
    const dialog = screen.getByRole('dialog', { name: '信任为只读' })
    expect(dialog).toHaveTextContent('发送模型生成的参数')
    await user.click(within(dialog).getByRole('button', { name: '取消' }))
    // 取消后授权方式保持"禁用"，也没有向服务器提交任何变更。
    expect(policy).toHaveTextContent('禁用')
    expect(fetchMock.mock.calls.some(([url]) => url.endsWith('/tools/7'))).toBe(false)
  })

  it('工具较多的连接展开后可按名称或说明过滤', async () => {
    const user = userEvent.setup()
    const original = stubSuccessFetch().getMockImplementation()
    const tool = (id: number, name: string, description: string): MCPConnection['tools'][number] =>
      ({ id, version: 1, name, description, policy: 'approval_required', trusted_read_allowed: true })
    const connection: MCPConnection = {
      id: 5, name: '代码托管', endpoint: 'https://example.net/mcp', enabled: true, version: 1,
      has_bearer_token: true,
      tools: [tool(1, 'create_branch', '创建分支'), tool(2, 'delete_file', '删除文件'), tool(3, 'get_me', '读取当前账号'),
        tool(4, 'list_tags', '列出标签'), tool(5, 'merge_pull_request', '合并请求'), tool(6, 'fork_repository', '复刻仓库'),
        tool(7, 'search_issues', '搜索议题')],
    }
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.endsWith('/mcp/connections')) return jsonResponse(envelope({ items: [connection] }))
      return original?.(url)
    }))
    renderApp('/settings/mcp')

    await user.click(await screen.findByRole('button', { name: '7 个工具' }))
    const search = screen.getByRole('textbox', { name: '搜索 代码托管 的工具' })
    expect(screen.getAllByRole('combobox', { name: /的授权方式/ })).toHaveLength(7)

    await user.type(search, 'iss')
    expect(screen.getAllByRole('combobox', { name: /的授权方式/ })).toHaveLength(1)
    expect(screen.getByRole('combobox', { name: 'search_issues 的授权方式' })).toBeInTheDocument()

    await user.clear(search)
    await user.type(search, '删除')
    expect(screen.getByRole('combobox', { name: 'delete_file 的授权方式' })).toBeInTheDocument()

    await user.type(search, 'zzz')
    expect(screen.getByText('没有匹配的工具。')).toBeInTheDocument()
    expect(screen.queryAllByRole('combobox', { name: /的授权方式/ })).toHaveLength(0)
  })

  it('MCP 编辑不回填令牌，未更换时也不会把空令牌提交为清除', async () => {
    const user = userEvent.setup()
    const original = stubSuccessFetch().getMockImplementation()
    const connection = { id: 3, name: '文档服务', endpoint: 'https://example.net/mcp', enabled: false, version: 1, has_bearer_token: true, tools: [] }
    const patch = vi.fn()
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('/mcp/connections/3') && init?.method === 'PATCH') {
        patch(JSON.parse(String(init.body)))
        return jsonResponse(envelope(connection))
      }
      if (url.endsWith('/mcp/connections')) return jsonResponse(envelope({ items: [connection] }))
      return original?.(url)
    }))
    renderApp('/settings/mcp')
    const section = await screen.findByRole('region', { name: '自定义连接' })
    await user.click(await within(section).findByRole('button', { name: '编辑' }))
    const dialog = screen.getByRole('dialog', { name: '编辑 MCP 连接' })
    expect(within(dialog).getByLabelText('Bearer 令牌（可选）')).toHaveValue('')
    await user.click(within(dialog).getByRole('button', { name: '保存连接' }))
    expect(patch).toHaveBeenCalledExactlyOnceWith({ name: '文档服务', endpoint: 'https://example.net/mcp' })
  })

  it('连接权限快捷键按三档批量更新，允许所有工具需确认并提示', async () => {
    const user = userEvent.setup()
    const fallback = stubSuccessFetch().getMockImplementation()
    const tool = (id: number, name: string, readOnly: boolean): MCPConnection['tools'][number] => ({
      id, version: 1, name, description: '', policy: 'approval_required', trusted_read_allowed: readOnly,
    })
    let connection: MCPConnection = {
      id: 3, name: '团队服务', endpoint: 'https://tools.example.net/mcp', enabled: true, version: 1,
      has_bearer_token: true, permission: 'always_ask', tools: [tool(7, 'search', true), tool(8, 'write', false)],
    }
    const permission = vi.fn()
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('/mcp/connections/3/permission') && init?.method === 'PUT') {
        const { mode } = JSON.parse(String(init.body))
        permission(mode)
        connection = { ...connection, permission: mode }
        return jsonResponse(envelope(connection))
      }
      if (url.endsWith('/mcp/connections')) return jsonResponse(envelope({ items: [connection] }))
      return fallback?.(url)
    }))
    renderApp('/settings/mcp')

    const section = within(await screen.findByRole('region', { name: '自定义连接' }))
    await user.click(await section.findByRole('button', { name: /2 个工具/ }))
    const selector = await section.findByRole('combobox', { name: '团队服务 的权限' })
    expect(selector).toHaveTextContent('始终询问')

    await user.click(selector)
    await user.click(screen.getByRole('option', { name: /允许只读工具/ }))
    await waitFor(() => expect(permission).toHaveBeenLastCalledWith('read_only'))
    expect(await screen.findByText('已允许只读工具自动执行；写工具仍需审批')).toBeInTheDocument()
    await waitFor(() => expect(selector).toHaveTextContent('允许只读工具'))

    await user.click(selector)
    await user.click(screen.getByRole('option', { name: /允许所有工具/ }))
    const cancelled = screen.getByRole('dialog', { name: '允许所有工具' })
    expect(cancelled).toHaveTextContent('包括写入和删除类操作')
    await user.click(within(cancelled).getByRole('button', { name: '取消' }))
    expect(permission).toHaveBeenCalledTimes(1)

    await user.click(selector)
    await user.click(screen.getByRole('option', { name: /允许所有工具/ }))
    const confirmed = screen.getByRole('dialog', { name: '允许所有工具' })
    await user.click(within(confirmed).getByRole('button', { name: '确认允许' }))
    await waitFor(() => expect(permission).toHaveBeenLastCalledWith('all'))
    expect(await screen.findByText('已允许所有工具自动执行；外部操作将不再逐次确认')).toBeInTheDocument()
    await waitFor(() => expect(selector).toHaveTextContent('允许所有工具'))
    expect(section.getByText('所有工具免审批')).toBeInTheDocument()
  })

  it('逐工具允许所有工具需要高风险确认后才提交', async () => {
    const user = userEvent.setup()
    const fallback = stubSuccessFetch().getMockImplementation()
    let tool: MCPConnection['tools'][number] = {
      id: 7, version: 2, name: 'write', description: '', policy: 'disabled', trusted_read_allowed: false,
    }
    const connection: MCPConnection = {
      id: 3, name: '团队服务', endpoint: 'https://tools.example.net/mcp', enabled: true, version: 1,
      has_bearer_token: true, permission: 'custom', tools: [tool],
    }
    const patch = vi.fn()
    vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
      if (url.endsWith('/mcp/connections/3/tools/7') && init?.method === 'PATCH') {
        const body = JSON.parse(String(init.body))
        patch(body)
        tool = { ...tool, policy: body.policy, version: tool.version + 1 }
        return jsonResponse(envelope(tool))
      }
      if (url.endsWith('/mcp/connections')) return jsonResponse(envelope({ items: [{ ...connection, tools: [tool] }] }))
      return fallback?.(url)
    }))
    renderApp('/settings/mcp')

    const section = within(await screen.findByRole('region', { name: '自定义连接' }))
    await user.click(await section.findByRole('button', { name: /1 个工具/ }))
    const policy = await section.findByRole('combobox', { name: 'write 的授权方式' })
    await user.click(policy)
    await user.click(screen.getByRole('option', { name: /允许所有工具/ }))
    const dialog = screen.getByRole('dialog', { name: '允许所有工具' })
    expect(dialog).toHaveTextContent('包括写入和删除类操作')
    await user.click(within(dialog).getByRole('button', { name: '取消' }))
    expect(patch).not.toHaveBeenCalled()
    expect(policy).toHaveTextContent('禁用')

    await user.click(policy)
    await user.click(screen.getByRole('option', { name: /允许所有工具/ }))
    await user.click(within(screen.getByRole('dialog', { name: '允许所有工具' })).getByRole('button', { name: '确认允许' }))
    await waitFor(() => expect(patch).toHaveBeenCalledExactlyOnceWith({ version: 2, policy: 'trusted_all' }))
    expect(await screen.findByText('已允许该工具自动执行；外部操作将不再逐次确认')).toBeInTheDocument()
  })

  it('没有受支持工具时禁用连接权限快捷键', async () => {
    const user = userEvent.setup()
    const fallback = stubSuccessFetch().getMockImplementation()
    const connection: MCPConnection = {
      id: 3, name: '团队服务', endpoint: 'https://tools.example.net/mcp', enabled: true, version: 1,
      has_bearer_token: true, permission: 'unset',
      tools: [{ id: 7, version: 1, name: 'broken', description: '', policy: 'disabled',
        trusted_read_allowed: false, unsupported_reason: 'unsupported_input_schema' }],
    }
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.endsWith('/mcp/connections')) return jsonResponse(envelope({ items: [connection] }))
      return fallback?.(url)
    }))
    renderApp('/settings/mcp')

    const section = within(await screen.findByRole('region', { name: '自定义连接' }))
    await user.click(await section.findByRole('button', { name: /1 个工具/ }))
    expect(section.getByRole('combobox', { name: '团队服务 的权限' })).toBeDisabled()
    expect(section.getByRole('combobox', { name: '团队服务 的权限' })).toHaveTextContent('未设置')
  })
})

describe('系统状态子页', () => {
  it('成功时展示依赖与迁移状态', async () => {
    stubSuccessFetch()

    renderApp('/settings/status')

    expect(await screen.findByText('PostgreSQL')).toBeInTheDocument()
    // postgres、pgvector、对象存储三项都是 up
    expect(screen.getAllByText('正常')).toHaveLength(3)
    expect(screen.getByText('对象存储 MinIO')).toBeInTheDocument()
    expect(screen.getByText('已是最新')).toBeInTheDocument()
    expect(screen.getByText(/当前版本 1 \/ 代码最新 1/)).toBeInTheDocument()
  })

  it('对象存储故障时单独报出，不牵连其他依赖', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: string) => {
        if (input.endsWith('/system/status')) {
          return jsonResponse(
            envelope(
              systemStatusFixture({
                storage: { status: 'down', detail: 'endpoint unreachable or credentials rejected' },
              }),
            ),
          )
        }
        throw new Error(`unexpected url: ${input}`)
      }),
    )

    renderApp('/settings/status')

    expect(await screen.findByText('对象存储 MinIO')).toBeInTheDocument()
    // 只剩 postgres 与 pgvector 是"正常"
    expect(screen.getAllByText('正常')).toHaveLength(2)
    expect(screen.getByText('不可用')).toBeInTheDocument()
    expect(screen.getByText('endpoint unreachable or credentials rejected')).toBeInTheDocument()
  })

  it('后端未启动时给出失败原因和重试入口', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => {
        throw new TypeError('Failed to fetch')
      }),
    )

    renderApp('/settings/status')

    expect(await screen.findByText('读取系统状态失败')).toBeInTheDocument()
    expect(screen.getByText(/无法连接后端服务/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重试' })).toBeVisible()
  })

  it('非 2xx 时只展示可读文案，不展示请求编号', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => jsonResponse({ code: 'INTERNAL', message: '系统暂时无法完成此操作，请稍后重试', request_id: 'req-500' }, 500)),
    )

    renderApp('/settings/status')

    expect(await screen.findByText(/系统暂时无法完成此操作，请稍后重试/)).toBeInTheDocument()
    expect(screen.queryByText(/req-500/)).not.toBeInTheDocument()
  })

  it('重试会重新请求并恢复正常展示', async () => {
    const user = userEvent.setup()
    let attempt = 0
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => {
        attempt += 1
        if (attempt === 1) {
          throw new TypeError('Failed to fetch')
        }
        return jsonResponse(envelope(systemStatusFixture()))
      }),
    )

    renderApp('/settings/status')

    await user.click(await screen.findByRole('button', { name: '重试' }))

    expect(await screen.findByText('PostgreSQL')).toBeInTheDocument()
    expect(screen.queryByText('读取系统状态失败')).not.toBeInTheDocument()
  })
})

describe('运行配置子页', () => {
  it('展示脱敏配置与向量模型状态', async () => {
    stubSuccessFetch()

    renderApp('/settings/runtime')

    expect(await screen.findByText('128,000 tokens')).toBeInTheDocument()
    expect(screen.getByText('8,192 tokens')).toBeInTheDocument()
    expect(screen.getByText('6,400 tokens')).toBeInTheDocument()
    expect(screen.getByText('24')).toBeInTheDocument()
    expect(screen.getByText('未配置模型 · 未配置')).toBeInTheDocument()
  })

  it('向量模型测试失败只弹一条可关闭的提示，不展示诊断编号', async () => {
    const user = userEvent.setup()
    const get = stubSuccessFetch().getMockImplementation()
    vi.stubGlobal('fetch', vi.fn(async (url: string) => {
      if (url.endsWith('/settings')) {
        const settings = settingsFixture()
        return jsonResponse(envelope({ ...settings, embedding: { ...settings.embedding, api_key_configured: true } }))
      }
      if (url.endsWith('/settings/embedding/test')) {
        return jsonResponse({ code: 'UPSTREAM_FAILED', message: '模型密钥已过期', request_id: 'req-probe' }, 502)
      }
      return get?.(url)
    }))
    renderApp('/settings/runtime')

    await user.click(await screen.findByRole('button', { name: '测试向量模型' }))
    const toast = await screen.findByRole('alert')
    expect(toast).toHaveTextContent('操作失败')
    expect(toast).toHaveTextContent('模型密钥已过期')
    expect(screen.queryByText(/req-probe|UPSTREAM_FAILED/)).not.toBeInTheDocument()
    await user.click(within(toast).getByRole('button', { name: '关闭提示' }))
    expect(screen.queryByText(/模型密钥已过期/)).not.toBeInTheDocument()
  })

  it('后端未启动时给出失败原因和重试入口', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => {
        throw new TypeError('Failed to fetch')
      }),
    )

    renderApp('/settings/runtime')

    expect(await screen.findByText('读取配置失败')).toBeInTheDocument()
    expect(screen.getByText(/无法连接后端服务/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重试' })).toBeVisible()
  })
})

describe('子页隔离与加载态', () => {
  it('一个子页的接口失败不影响另一个子页', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      if (input.endsWith('/system/status')) throw new TypeError('Failed to fetch')
      return jsonResponse(envelope(settingsFixture()))
    }))

    const status = renderApp('/settings/status')
    expect(await screen.findByText('读取系统状态失败')).toBeInTheDocument()
    status.unmount()

    renderApp('/settings/runtime')
    expect(await screen.findByText('128,000 tokens')).toBeInTheDocument()
    expect(screen.queryByText('读取系统状态失败')).not.toBeInTheDocument()
  })

  it('各子页加载中显示自己的骨架而不是空白', () => {
    // 永不 resolve：停在 pending 态才能断言加载态
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(() => {})))

    const models = renderApp('/settings/models')
    expect(screen.getAllByText('正在加载')).toHaveLength(1)
    models.unmount()

    const status = renderApp('/settings/status')
    expect(screen.getAllByText('正在加载')).toHaveLength(1)
    status.unmount()

    renderApp('/settings/runtime')
    expect(screen.getAllByText('正在加载')).toHaveLength(1)
  })
})
