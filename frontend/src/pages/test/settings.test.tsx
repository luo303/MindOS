import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import type { MCPConnection } from '@/api/types'
import { envelope, jsonResponse, chatModelFixture, settingsFixture, systemStatusFixture } from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

afterEach(() => {
  vi.unstubAllGlobals()
})

/** 为设置页的独立查询提供默认响应。 */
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
    if (input.endsWith('/mcp/connections')) {
      return jsonResponse({ code: 'MCP_DISABLED', message: '此部署未启用 MCP' }, 503)
    }
    throw new Error(`unexpected url: ${input}`)
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

describe('设置页', () => {
  it('侧栏分类导航跟随滚动：滚动到哪个区块，高亮就落在哪里', async () => {
    // jsdom 的 getBoundingClientRect 恒为 0，导航正是靠它判断"哪个区块顶部
    // 已越过判定线"。这里按区块 id 提供一套自上而下的 top，模拟真实视口：
    // 当前滚动位置下（判定线约在容器顶+24px）最多只有一个区块算是"当前"。
    const makeRect = (top: number): DOMRect => ({
      top, bottom: top + 200, left: 0, right: 1200, width: 1200, height: 200, x: 0, y: top, toJSON: () => {},
    })
    const mockRect = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      const top =
        this.id === 'settings-models' ? 80 :
        this.id === 'settings-mcp' ? 320 :
        this.id === 'settings-status' ? 620 :
        this.id === 'settings-runtime' ? 940 : 0
      return makeRect(top)
    })
    stubSuccessFetch()
    renderApp('/settings')
    await screen.findByText('PostgreSQL')

    const sidebar = document.querySelector('.module-sidebar')
    expect(sidebar).not.toBeNull()
    const active = () => sidebar!.querySelector('button[aria-current="location"]')?.textContent?.trim()

    // 顶部：只有第一个区块在判定线之上
    expect(active()).toBe('对话模型')

    // 滚动到 MCP：判定线是 scroller.top+24=24，MCP 顶压在 20（≤24），
    // 系统状态以下仍 >24，所以最后一个越过判定线的是 MCP。
    mockRect.mockImplementation(function (this: HTMLElement) {
      const top =
        this.id === 'settings-models' ? -200 :
        this.id === 'settings-mcp' ? 20 :
        this.id === 'settings-status' ? 300 :
        this.id === 'settings-runtime' ? 600 : 0
      return makeRect(top)
    })
    document.querySelector('[data-settings-scroll]')?.dispatchEvent(new Event('scroll'))
    // setState 后渲染是异步的，等 React commit 再断言。
    await waitFor(() => expect(active()).toBe('MCP 连接'))

    // 继续滚到运行配置：四个区块顶全部 ≤24，最后一个（运行配置）胜出。
    mockRect.mockImplementation(function (this: HTMLElement) {
      const top =
        this.id === 'settings-models' ? -500 :
        this.id === 'settings-mcp' ? -280 :
        this.id === 'settings-status' ? -60 :
        this.id === 'settings-runtime' ? 20 : 0
      return makeRect(top)
    })
    document.querySelector('[data-settings-scroll]')?.dispatchEvent(new Event('scroll'))
    await waitFor(() => expect(active()).toBe('运行配置'))
  })

  it('设置页不再提供 GitHub 账号绑定', async () => {
    const fetchMock = stubSuccessFetch()
    renderApp('/settings')

    await screen.findByText('PostgreSQL')
    expect(fetchMock.mock.calls.some(([url]) => url.includes('/auth/github'))).toBe(false)
    expect(screen.queryByRole('button', { name: '绑定 GitHub' })).not.toBeInTheDocument()
  })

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

    renderApp('/settings')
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

    const mcp = within(screen.getByRole('region', { name: 'MCP 连接' }))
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

    const first = renderApp('/settings?mcp_oauth=failed')
    let mcp = within(screen.getByRole('region', { name: 'MCP 连接' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('MCP 授权失败')
    const authorize = await mcp.findByRole('button', { name: '授权' })
    expect(mcp.getByText('待授权')).toBeInTheDocument()
    expect(mcp.getByRole('button', { name: '删除' })).toBeEnabled()
    expect(mcp.queryByRole('switch', { name: '启用 团队服务' })).not.toBeInTheDocument()
    expect(mcp.queryByRole('button', { name: '测试并刷新' })).not.toBeInTheDocument()
    await user.click(authorize)
    expect(assign).toHaveBeenCalledExactlyOnceWith(authorizationUrl)
    first.unmount()

    renderApp('/settings?mcp_oauth=authorized')
    mcp = within(screen.getByRole('region', { name: 'MCP 连接' }))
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

    renderApp('/settings')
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
    renderApp('/settings')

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
    renderApp('/settings')

    await user.click(await screen.findByRole('button', { name: '7 个工具' }))
    const search = screen.getByRole('textbox', { name: '搜索 代码托管 的工具' })
    expect(screen.getAllByRole('combobox')).toHaveLength(7)

    await user.type(search, 'iss')
    expect(screen.getAllByRole('combobox')).toHaveLength(1)
    expect(screen.getByRole('combobox', { name: 'search_issues 的授权方式' })).toBeInTheDocument()

    await user.clear(search)
    await user.type(search, '删除')
    expect(screen.getByRole('combobox', { name: 'delete_file 的授权方式' })).toBeInTheDocument()

    await user.type(search, 'zzz')
    expect(screen.getByText('没有匹配的工具。')).toBeInTheDocument()
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument()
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
    renderApp('/settings')
    const section = await screen.findByRole('region', { name: 'MCP 连接' })
    await user.click(await within(section).findByRole('button', { name: '编辑' }))
    const dialog = screen.getByRole('dialog', { name: '编辑 MCP 连接' })
    expect(within(dialog).getByLabelText('Bearer 令牌（可选）')).toHaveValue('')
    await user.click(within(dialog).getByRole('button', { name: '保存连接' }))
    expect(patch).toHaveBeenCalledExactlyOnceWith({ name: '文档服务', endpoint: 'https://example.net/mcp' })
  })

  it('在独立弹框新增与编辑模型，关闭后恢复触发按钮焦点', async () => {
    const user = userEvent.setup()
    const model = chatModelFixture()
    stubSuccessFetch(() => [model])
    const { container } = renderApp('/settings')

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
    renderApp('/settings')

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
    renderApp('/settings')

    await user.click(await screen.findByRole('button', { name: '测试向量模型' }))
    const toast = await screen.findByRole('alert')
    expect(toast).toHaveTextContent('操作失败')
    expect(toast).toHaveTextContent('模型密钥已过期')
    expect(screen.queryByText(/req-probe|UPSTREAM_FAILED/)).not.toBeInTheDocument()
    await user.click(within(toast).getByRole('button', { name: '关闭提示' }))
    expect(screen.queryByText(/模型密钥已过期/)).not.toBeInTheDocument()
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
    renderApp('/settings')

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

  it('加载中显示骨架而不是空白', () => {
    // 永不 resolve：停在 pending 态才能断言加载态
    vi.stubGlobal('fetch', vi.fn(() => new Promise<Response>(() => {})))

    renderApp('/settings')

    // 系统状态、运行配置、对话模型三块各自有加载占位
    expect(screen.getAllByText('正在加载')).toHaveLength(3)
  })

  it('成功时展示依赖、迁移与脱敏配置', async () => {
    stubSuccessFetch()

    renderApp('/settings')

    expect(await screen.findByText('PostgreSQL')).toBeInTheDocument()
    // postgres、pgvector、对象存储三项都是 up
    expect(screen.getAllByText('正常')).toHaveLength(3)
    expect(screen.getByText('对象存储 MinIO')).toBeInTheDocument()
    expect(screen.getByText('已是最新')).toBeInTheDocument()
    expect(screen.getByText(/当前版本 1 \/ 代码最新 1/)).toBeInTheDocument()
    expect(screen.getByText('未配置模型 · 未配置')).toBeInTheDocument()
    expect(screen.getByText('128,000 tokens')).toBeInTheDocument()
    expect(screen.getByText('8,192 tokens')).toBeInTheDocument()
    expect(screen.getByText('6,400 tokens')).toBeInTheDocument()
    expect(screen.getByText('24')).toBeInTheDocument()
    // 对话模型卡片独立请求 /chat-models，也要渲染出来
    expect(await screen.findByText('讯飞 Spark')).toBeInTheDocument()
    expect(screen.getByText('Key ****wxyz')).toBeInTheDocument()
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
        return jsonResponse(envelope(settingsFixture()))
      }),
    )

    renderApp('/settings')

    expect(await screen.findByText('对象存储 MinIO')).toBeInTheDocument()
    // 只剩 postgres 与 pgvector 是"正常"
    expect(screen.getAllByText('正常')).toHaveLength(2)
    expect(screen.getByText('不可用')).toBeInTheDocument()
    expect(screen.getByText('endpoint unreachable or credentials rejected')).toBeInTheDocument()
  })

  it('后端未启动时两块卡片各自给出失败原因和重试入口', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: string) => {
        if (input.endsWith('/mcp/connections')) return jsonResponse({ code: 'MCP_DISABLED', message: '此部署未启用 MCP' }, 503)
        throw new TypeError('Failed to fetch')
      }),
    )

    renderApp('/settings')

    expect(await screen.findByText('读取系统状态失败')).toBeInTheDocument()
    expect(screen.getByText('读取配置失败')).toBeInTheDocument()
    // 三块卡片（系统状态 / 运行配置 / 对话模型）各自报一次
    expect(screen.getAllByText(/无法连接后端服务/)).toHaveLength(3)
    // 对话模型卡片独立重试；另外两块使用页面的刷新逻辑。
    expect(screen.getAllByRole('button', { name: '重试' })).toHaveLength(2)
    expect(screen.getByRole('button', { name: '重试读取模型' })).toBeVisible()
  })

  it('非 2xx 时只展示可读文案，不展示请求编号', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: string) => {
        if (input.endsWith('/mcp/connections')) return jsonResponse({ code: 'MCP_DISABLED', message: '此部署未启用 MCP' }, 503)
        return jsonResponse({ code: 'INTERNAL', message: '系统暂时无法完成此操作，请稍后重试', request_id: 'req-500' }, 500)
      }),
    )

    renderApp('/settings')

    // 三个请求拿到同一份错误体，三块卡片都会展示（不是只报第一块）
    await waitFor(() => {
      expect(screen.getAllByText(/系统暂时无法完成此操作，请稍后重试/)).toHaveLength(3)
    })
    expect(screen.queryByText(/req-500/)).not.toBeInTheDocument()
  })

  it('重试会重新请求并恢复正常展示', async () => {
    const user = userEvent.setup()
    let attempt = 0
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: string) => {
        if (input.endsWith('/mcp/connections')) return jsonResponse({ code: 'MCP_DISABLED', message: '此部署未启用 MCP' }, 503)
        attempt += 1
        // 前两次（首屏两个请求）失败，重试后的请求成功
        if (attempt <= 2) {
          throw new TypeError('Failed to fetch')
        }
        if (input.endsWith('/system/status')) {
          return jsonResponse(envelope(systemStatusFixture()))
        }
        return jsonResponse(envelope(settingsFixture()))
      }),
    )

    renderApp('/settings')

    const retryButtons = await screen.findAllByRole('button', { name: '重试' })
    await user.click(retryButtons[0] as HTMLElement)

    expect(await screen.findByText('PostgreSQL')).toBeInTheDocument()
    expect(screen.queryByText('读取系统状态失败')).not.toBeInTheDocument()
  })
})
