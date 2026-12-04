import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import {
  chunkFixture,
  documentFixture,
  documentListFixture,
  envelope,
  settingsFixture,
} from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

import { chunkList, jsonOk, mockKnowledgeFetch } from './knowledge-fixtures'

const { fetchMock, mockDocument } = mockKnowledgeFetch()

describe('知识库页面', () => {
  it('显示文档列表与分块偏移', async () => {
    const doc = documentFixture({ chunk_count: 1 })
    mockDocument(doc, '# 标题\n\n第一段正文。')

    renderApp('/knowledge')

    expect(await screen.findByText('集成测试笔记')).toBeInTheDocument()
    // Markdown 文档的分块按正文渲染，不再显示原始 # 标记。
    expect(await screen.findByRole('heading', { name: '标题' })).toBeInTheDocument()
    expect(screen.getByText('第一段正文。')).toBeInTheDocument()
    expect(screen.getByText('已向量化')).toBeInTheDocument()
    expect(screen.getByText(/\[0, 12\)/)).toBeInTheDocument()
  })

  it('点击左侧列表后右侧展示对应文档', async () => {
    mockDocument(documentFixture({ title: '左侧选中的文档' }), '正文')
    const user = userEvent.setup()
    renderApp('/knowledge')

    const list = screen.getByRole('region', { name: '文档列表' })
    const row = await within(list).findByRole('button', { name: /左侧选中的文档/ })
    await user.click(row)

    const detail = screen.getByRole('region', { name: '文档详情' })
    expect(within(detail).getByRole('heading', { name: '左侧选中的文档' })).toBeInTheDocument()
  })

  it('重建向量走 embed 接口，不触发重新切分', async () => {
    const user = userEvent.setup()
    const doc = documentFixture({ chunk_count: 1 })
    const calls: string[] = []
    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      calls.push(`${init?.method ?? 'GET'} ${url}`)
      if (url === '/api/v1/documents?limit=20&offset=0') {
        return jsonOk(envelope(documentListFixture([doc])))
      }
      if (url === `/api/v1/documents/${doc.id}`) {
        return jsonOk(envelope(doc))
      }
      if (url === `/api/v1/documents/${doc.id}/chunks?limit=100&offset=0`) {
        return jsonOk(envelope(chunkList([chunkFixture({})])))
      }
      if (url === `/api/v1/documents/${doc.id}/embed`) {
        return jsonOk(envelope({ ...doc, message_id: 'msg-1' }), 202)
      }
      return jsonOk({ code: 'NOT_FOUND', message: 'unexpected url: ' + url }, 404)
    })

    renderApp('/knowledge')

    // 已向量化时按钮文案是"重建向量"：换模型只该重算向量，不该重切分块。
    await user.click(await screen.findByRole('button', { name: '重建向量' }))
    await waitFor(() => {
      expect(calls).toContain(`POST /api/v1/documents/${doc.id}/embed`)
    })
    expect(calls.some((call) => call.includes('/reindex'))).toBe(false)
  })

  it('未配置向量模型时如实显示状态并给出去处', async () => {
    const doc = documentFixture({
      embedding: {
        status: 'skipped',
        model: '',
        dimensions: 0,
        chunks: 0,
        embedded_at: null,
        error_code: 'not_configured',
        error_message: '未配置向量模型，本次只做切分',
      },
    })
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/v1/documents?limit=20&offset=0') {
        return jsonOk(envelope(documentListFixture([doc])))
      }
      if (url === `/api/v1/documents/${doc.id}`) {
        return jsonOk(envelope(doc))
      }
      if (url === `/api/v1/documents/${doc.id}/chunks?limit=100&offset=0`) {
        return jsonOk(envelope(chunkList([])))
      }
      if (url === '/api/v1/settings') {
        return jsonOk(
          envelope(
            settingsFixture({
              embedding: { api_base: '', model: '', api_key_masked: '', api_key_configured: false },
            }),
          ),
        )
      }
      return jsonOk({ code: 'NOT_FOUND', message: 'unexpected url: ' + url }, 404)
    })

    renderApp('/knowledge')

    expect(await screen.findByText('未配置向量模型')).toBeInTheDocument()
  })

  it('空列表显示空态而不是空白面板', async () => {
    fetchMock.mockImplementation(() => jsonOk(envelope(documentListFixture([]))))

    renderApp('/knowledge')

    expect(await screen.findByText('还没有文档')).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: '文档详情' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '上传文件' })).toBeEnabled()
  })

  it('列表请求失败时给出原因与重试', async () => {
    fetchMock.mockImplementation(() =>
      jsonOk({ code: 'INTERNAL', message: 'database unreachable', request_id: 'req-500' }, 500),
    )

    renderApp('/knowledge')

    expect(await screen.findByText('读取文档列表失败')).toBeInTheDocument()
    expect(screen.getByText('database unreachable')).toBeInTheDocument()
    expect(screen.queryByText(/req-500/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '重试' })).toBeInTheDocument()
  })

  it('后台处理完成后自动刷新分块，不需要手动切换文档', async () => {
    const pending = documentFixture({ id: 12, status: 'pending', chunk_count: 0 })
    const ready = { ...pending, status: 'ready' as const, chunk_count: 1 }
    let processed = false

    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input)
      const doc = processed ? ready : pending
      if (url === '/api/v1/documents?limit=20&offset=0') {
        return jsonOk(envelope(documentListFixture([doc])))
      }
      if (url === '/api/v1/documents/12') {
        return jsonOk(envelope(doc))
      }
      if (url === '/api/v1/documents/12/chunks?limit=100&offset=0') {
        return jsonOk(
          envelope(
            processed
              ? chunkList([chunkFixture({ content: '轮询拿到的分块内容' })])
              : { items: [], total: 0, limit: 100, offset: 0 },
          ),
        )
      }
      return jsonOk({ code: 'NOT_FOUND', message: url }, 404)
    })

    renderApp('/knowledge')

    expect(await screen.findByText('待处理')).toBeInTheDocument()
    expect(screen.queryByText(/轮询拿到的分块内容/)).not.toBeInTheDocument()

    // 后台这一刻处理完了；页面应当在下一轮轮询里自己拿到分块。
    processed = true
    expect(
      await screen.findByText(/轮询拿到的分块内容/, undefined, { timeout: 5000 }),
    ).toBeInTheDocument()
  })

  it('处理中的文档可以取消，请求打到 cancel 接口', async () => {
    const user = userEvent.setup()
    const pending = documentFixture({ id: 11, status: 'pending', chunk_count: 0 })
    const cancelled = { ...pending, status: 'failed' as const, error_code: 'cancelled', error_message: '处理已取消' }

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url === '/api/v1/documents/11/cancel' && init?.method === 'POST') {
        return jsonOk(envelope(cancelled))
      }
      if (url === '/api/v1/documents?limit=20&offset=0') {
        return jsonOk(envelope(documentListFixture([pending])))
      }
      if (url === '/api/v1/documents/11') {
        return jsonOk(envelope(pending))
      }
      if (url === '/api/v1/documents/11/chunks?limit=100&offset=0') {
        return jsonOk(envelope({ items: [], total: 0, limit: 100, offset: 0 }))
      }
      return jsonOk({ code: 'NOT_FOUND', message: url }, 404)
    })

    renderApp('/knowledge')
    await screen.findByText('集成测试笔记')

    await user.click(await screen.findByRole('button', { name: '取消处理' }))

    await vi.waitFor(() => {
      const call = fetchMock.mock.calls.find(([url]) => String(url) === '/api/v1/documents/11/cancel')
      expect(call).toBeDefined()
    })
  })
})

describe('知识库页面的文档管理', () => {
  it('详情保留分类、标签与可展开的文件信息', async () => {
    const user = userEvent.setup()
    const doc = documentFixture({ collection: '工作', tags: ['go', '检索'] })
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/v1/documents?limit=20&offset=0') {
        return jsonOk(envelope(documentListFixture([doc])))
      }
      if (url === `/api/v1/documents/${doc.id}`) {
        return jsonOk(envelope(doc))
      }
      if (url === `/api/v1/documents/${doc.id}/chunks?limit=100&offset=0`) {
        return jsonOk(envelope(chunkList([chunkFixture()])))
      }
      return jsonOk({ code: 'NOT_FOUND', message: url }, 404)
    })

    renderApp('/knowledge')

    const detail = within(await screen.findByRole('region', { name: '文档详情' }))
    await user.click(await detail.findByText('文件信息'))
    expect(detail.getByText(/^sha256:/)).toBeVisible()
    expect(detail.getByText('工作')).toBeInTheDocument()
    expect(detail.getByText('go')).toBeInTheDocument()
    expect(detail.getByText('检索')).toBeInTheDocument()
  })

  it('按标签筛选时把条件带进查询参数', async () => {
    const user = userEvent.setup()
    const tagged = documentFixture({ id: 5, title: '带 go 标签', tags: ['go'] })
    const requested: string[] = []
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input)
      requested.push(url)
      if (url === '/api/v1/documents?limit=20&offset=0' || url === '/api/v1/documents?limit=20&offset=0&tag=go') {
        return jsonOk(envelope(documentListFixture([tagged])))
      }
      if (url === `/api/v1/documents/${tagged.id}`) {
        return jsonOk(envelope(tagged))
      }
      if (url === `/api/v1/documents/${tagged.id}/chunks?limit=100&offset=0`) {
        return jsonOk(envelope(chunkList([chunkFixture()])))
      }
      return jsonOk({ code: 'NOT_FOUND', message: url }, 404)
    })

    renderApp('/knowledge')
    await screen.findByText('带 go 标签')

    await user.click(screen.getByRole('button', { name: '筛选' }))
    await user.type(screen.getByLabelText('按标签筛选'), 'go')
    await user.click(screen.getByRole('button', { name: '应用筛选' }))

    await vi.waitFor(() => {
      expect(requested).toContain('/api/v1/documents?limit=20&offset=0&tag=go')
    })
  })

  it('在弹框编辑分类和标签，取消丢弃草稿，保存只提交改动字段', async () => {
    const user = userEvent.setup()
    const doc = documentFixture({ collection: '开发', tags: ['go'] })
    let current = doc
    const patch = vi.fn()
      .mockImplementationOnce(() => jsonOk({ code: 'INTERNAL_ERROR', message: '暂时无法保存' }, 500))
      .mockImplementationOnce(() => {
        current = { ...doc, tags: ['go', '检索'] }
        return jsonOk(envelope(current))
      })

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url === `/api/v1/documents/${doc.id}` && init?.method === 'PATCH') {
        return patch(JSON.parse(String(init.body)))
      }
      if (url === '/api/v1/documents?limit=20&offset=0') {
        return jsonOk(envelope(documentListFixture([current])))
      }
      if (url === `/api/v1/documents/${doc.id}`) {
        return jsonOk(envelope(current))
      }
      if (url === `/api/v1/documents/${doc.id}/chunks?limit=100&offset=0`) {
        return jsonOk(envelope(chunkList([chunkFixture()])))
      }
      return jsonOk({ code: 'NOT_FOUND', message: url }, 404)
    })

    renderApp('/knowledge')
    await screen.findByText('集成测试笔记')

    const editButton = await screen.findByRole('button', { name: '编辑分类与标签' })
    expect(screen.queryByLabelText('文档分类')).not.toBeInTheDocument()
    await user.click(editButton)
    const firstDialog = within(screen.getByRole('dialog', { name: '编辑分类与标签' }))
    expect(firstDialog.getByLabelText('文档标题')).toHaveValue(doc.title)
    expect(firstDialog.getByLabelText('文档标签')).toHaveValue('go')
    const collection = firstDialog.getByLabelText('文档分类')
    expect(collection).toHaveValue('开发')
    await user.type(collection, '草稿')
    await user.click(firstDialog.getByRole('button', { name: '取消' }))
    expect(patch).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    await user.click(editButton)
    const dialog = within(screen.getByRole('dialog', { name: '编辑分类与标签' }))
    expect(dialog.getByLabelText('文档分类')).toHaveValue('开发')
    const tagInput = dialog.getByLabelText('文档标签')
    await user.clear(tagInput)
    await user.type(tagInput, 'go, 检索')
    const save = dialog.getByRole('button', { name: '保存' })
    await user.click(save)
    expect(await dialog.findByRole('alert')).toHaveTextContent('暂时无法保存')
    expect(tagInput).toHaveValue('go, 检索')
    await user.click(save)

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(patch.mock.calls).toEqual([[{ tags: ['go', '检索'] }], [{ tags: ['go', '检索'] }]])
    const detail = screen.getByRole('region', { name: '文档详情' })
    expect(within(detail).getByText('检索')).toBeVisible()
  })

  it('重新切分调用 reindex 接口', async () => {
    const user = userEvent.setup()
    const doc = documentFixture()

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url === `/api/v1/documents/${doc.id}/reindex` && init?.method === 'POST') {
        return jsonOk(envelope({ ...doc, chunk_count: 3 }))
      }
      if (url === '/api/v1/documents?limit=20&offset=0') {
        return jsonOk(envelope(documentListFixture([doc])))
      }
      if (url === `/api/v1/documents/${doc.id}`) {
        return jsonOk(envelope(doc))
      }
      if (url === `/api/v1/documents/${doc.id}/chunks?limit=100&offset=0`) {
        return jsonOk(envelope(chunkList([chunkFixture()])))
      }
      return jsonOk({ code: 'NOT_FOUND', message: url }, 404)
    })

    renderApp('/knowledge')
    await screen.findByText('集成测试笔记')

    await user.click(await screen.findByRole('button', { name: '重新切分' }))

    await vi.waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([url, init]) => String(url) === `/api/v1/documents/${doc.id}/reindex` && init?.method === 'POST',
      )
      expect(call).toBeDefined()
    })
  })

  it('删除需要二次确认，确认后发出 DELETE 并清空选中', async () => {
    const user = userEvent.setup()
    const doc = documentFixture()
    let deleted = false

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url === `/api/v1/documents/${doc.id}` && init?.method === 'DELETE') {
        deleted = true
        return jsonOk(envelope({ id: doc.id }))
      }
      if (url === '/api/v1/documents?limit=20&offset=0') {
        return jsonOk(envelope(documentListFixture(deleted ? [] : [doc])))
      }
      if (url === `/api/v1/documents/${doc.id}`) {
        return jsonOk(envelope(doc))
      }
      if (url === `/api/v1/documents/${doc.id}/chunks?limit=100&offset=0`) {
        return jsonOk(envelope(chunkList([chunkFixture()])))
      }
      return jsonOk({ code: 'NOT_FOUND', message: url }, 404)
    })

    renderApp('/knowledge')
    await screen.findByText('集成测试笔记')

    const deleteButton = await screen.findByRole('button', { name: '删除' })
    await user.click(deleteButton)
    const dialog = screen.getByRole('dialog', { name: '删除文档' })
    expect(dialog).toHaveTextContent(doc.title)
    expect(dialog).toHaveTextContent('原始文件会一并移除')
    expect(within(dialog).getByRole('button', { name: '取消' })).toHaveFocus()
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(deleteButton).toHaveFocus()
    expect(deleted).toBe(false)

    await user.click(deleteButton)
    await user.click(within(screen.getByRole('dialog', { name: '删除文档' })).getByRole('button', { name: '确认删除' }))

    await vi.waitFor(() => {
      expect(deleted).toBe(true)
    })
    // 删掉当前文档后不能继续显示它——否则会立刻触发一次注定 404 的详情请求。
    expect(await screen.findByText('还没有文档')).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: '文档详情' })).not.toBeInTheDocument()
  })
})
