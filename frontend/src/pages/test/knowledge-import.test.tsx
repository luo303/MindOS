import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import {
  chunkFixture,
  documentFixture,
  documentListFixture,
  envelope,
} from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

import { chunkList, jsonOk, mockKnowledgeFetch } from './knowledge-fixtures'

const { fetchMock, mockDocument } = mockKnowledgeFetch()

async function selectUploadFile(user: ReturnType<typeof userEvent.setup>, file: File) {
  await user.click(screen.getByRole('button', { name: '上传文件' }))
  const dialog = screen.getByRole('dialog', { name: '导入文件' })
  await user.upload(within(dialog).getByLabelText('选择要导入的文件'), file)
}

describe('知识库导入', () => {
  it('新建笔记提交正文并在成功后刷新列表', async () => {
    const user = userEvent.setup()
    const created = documentFixture({ id: 9, title: '临时会议记录' })
    let listCalls = 0

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url === '/api/v1/documents?limit=20&offset=0') {
        listCalls += 1
        return jsonOk(envelope(documentListFixture(listCalls === 1 ? [] : [created])))
      }
      if (url === '/api/v1/documents/note') {
        return jsonOk(envelope(created), 201)
      }
      if (url === '/api/v1/documents/9') {
        return jsonOk(envelope(created))
      }
      if (url === '/api/v1/documents/9/chunks?limit=100&offset=0') {
        return jsonOk(envelope(chunkList([chunkFixture({ content: '# 临时会议记录\n\n正文。' })])))
      }
      throw new Error(`unexpected url: ${url} ${init?.method ?? 'GET'}`)
    })

    renderApp('/knowledge')
    await screen.findByText('还没有文档')

    await user.click(screen.getByRole('button', { name: '写笔记' }))
    await user.type(screen.getByLabelText('笔记标题'), '临时会议记录')
    await user.type(screen.getByLabelText('笔记正文'), '# 临时会议记录\n\n正文。')
    await user.click(screen.getByRole('button', { name: '保存笔记' }))

    await vi.waitFor(() => {
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/v1/documents/note',
        expect.objectContaining({ method: 'POST' }),
      )
    })
    const noteCall = fetchMock.mock.calls.find(([url]) => String(url) === '/api/v1/documents/note')
    expect(noteCall).toBeDefined()
    expect(JSON.parse(String(noteCall?.[1]?.body))).toEqual({
      title: '临时会议记录',
      content: '# 临时会议记录\n\n正文。',
    })
    // 成功后列表失效并重新请求，新文档出现在列表里。
    // 用 region 限定范围：详情卡片里也有同样的标题，全局查找会命中两个。
    const list = screen.getByRole('region', { name: '文档列表' })
    expect(await within(list).findByText('临时会议记录')).toBeInTheDocument()
  })

  it('打开导入弹框时不触发系统选择器，只有点击选择文件才触发', async () => {
    const user = userEvent.setup()
    mockDocument(documentFixture(), '正文')
    const openPicker = vi.spyOn(HTMLInputElement.prototype, 'click')
    renderApp('/knowledge')

    await user.click(await screen.findByRole('button', { name: '上传文件' }))
    const dialog = within(screen.getByRole('dialog', { name: '导入文件' }))
    expect(dialog.getByRole('button', { name: '开始导入' })).toBeDisabled()
    expect(openPicker).not.toHaveBeenCalled()

    await user.click(dialog.getByRole('button', { name: '选择文件' }))
    expect(openPicker).toHaveBeenCalledOnce()
    expect(openPicker.mock.contexts[0]).toBe(dialog.getByLabelText('选择要导入的文件'))
    openPicker.mockRestore()
  })

  it('上传文件走 multipart，大小写扩展名交给后端判断', async () => {
    const user = userEvent.setup()
    mockDocument(documentFixture(), '正文')

    renderApp('/knowledge')
    await screen.findByText('集成测试笔记')

    const file = new File(['# 笔记\n\n内容'], 'note.md', { type: 'text/markdown' })
    await selectUploadFile(user, file)
    // 选完文件先落到确认面板，不立刻上传。
    expect(await screen.findByText('note.md')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: '开始导入' }))

    await vi.waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([url, init]) => String(url) === '/api/v1/documents' && init?.method === 'POST',
      )
      expect(call).toBeDefined()
      expect(call?.[1]?.body).toBeInstanceOf(FormData)
      expect((call?.[1]?.body as FormData).get('file')).toBeInstanceOf(File)
      // 没填分类标签时不该凭空多出这两个字段。
      expect((call?.[1]?.body as FormData).get('collection')).toBeNull()
      expect((call?.[1]?.body as FormData).get('tags')).toBeNull()
    })
  })

  it('上传前可以填分类与标签，随 multipart 一起提交', async () => {
    const user = userEvent.setup()
    mockDocument(documentFixture(), '正文')

    renderApp('/knowledge')
    await screen.findByText('集成测试笔记')

    const file = new File(['# 笔记\n\n内容'], 'note.md', { type: 'text/markdown' })
    await selectUploadFile(user, file)
    await user.type(await screen.findByLabelText('文件分类'), '工作')
    await user.type(screen.getByLabelText('文件标签'), 'go, 检索')
    // 标签按逗号切分并去空白，与服务端规则一致。
    await user.click(screen.getByRole('button', { name: '开始导入' }))

    await vi.waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([url, init]) => String(url) === '/api/v1/documents' && init?.method === 'POST',
      )
      expect(call).toBeDefined()
      const body = call?.[1]?.body as FormData
      expect(body.get('collection')).toBe('工作')
      expect(body.get('tags')).toBe('go,检索')
    })
  })

  it('上传受理后提示后台解析并显示待处理状态', async () => {
    const user = userEvent.setup()
    const pendingDoc = documentFixture({ id: 8, title: '大文件', status: 'pending', chunk_count: 0 })

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url === '/api/v1/documents' && init?.method === 'POST') {
        // 202 的含义：受理成功，但内容还没处理。
        return jsonOk(
          envelope({ ...pendingDoc, existed: false, message_id: 'msg-202' }),
          202,
        )
      }
      if (url === '/api/v1/documents?limit=20&offset=0') {
        return jsonOk(envelope(documentListFixture([pendingDoc])))
      }
      if (url === `/api/v1/documents/${pendingDoc.id}`) {
        return jsonOk(envelope(pendingDoc))
      }
      if (url === `/api/v1/documents/${pendingDoc.id}/chunks?limit=100&offset=0`) {
        return jsonOk(envelope({ items: [], total: 0, limit: 100, offset: 0 }))
      }
      return jsonOk({ code: 'NOT_FOUND', message: url }, 404)
    })

    renderApp('/knowledge')
    await screen.findByText('大文件')

    const file = new File(['# 大文件'], 'big.md', { type: 'text/markdown' })
    await selectUploadFile(user, file)
    await user.click(await screen.findByRole('button', { name: '开始导入' }))

    // 文案不能再说"已导入"：分块还没生成，说导入完成是在骗用户。
    expect(await screen.findByText(/已受理《大文件》，正在后台解析/)).toBeInTheDocument()
    expect(screen.getAllByText('待处理').length).toBeGreaterThan(0)
  })

  // 回归用例：导入提示说"完成后会自动刷新"，那就必须真的自动出现分块。
  // 之前只有详情在轮询，分块停在旧结果，用户得切走再切回才看得到。

  it('取消后关闭面板且不发导入请求', async () => {
    const user = userEvent.setup()
    mockDocument(documentFixture(), '正文')

    renderApp('/knowledge')
    await screen.findByText('集成测试笔记')

    const file = new File(['# 笔记'], 'drop.md', { type: 'text/markdown' })
    await selectUploadFile(user, file)
    await user.click(await screen.findByRole('button', { name: '取消' }))

    expect(screen.queryByText('drop.md')).not.toBeInTheDocument()
    const posted = fetchMock.mock.calls.some(
      ([url, init]) => String(url) === '/api/v1/documents' && init?.method === 'POST',
    )
    expect(posted).toBe(false)
  })

  it('标签超出上限时给出提示并挡住提交', async () => {
    const user = userEvent.setup()
    mockDocument(documentFixture(), '正文')

    renderApp('/knowledge')
    await screen.findByText('集成测试笔记')

    const file = new File(['# 笔记\n\n内容'], 'note.md', { type: 'text/markdown' })
    await selectUploadFile(user, file)
    // 21 个标签：后端会拒，前端先挡住，不用等一次往返。
    const many = Array.from({ length: 21 }, (_, i) => `t${i}`).join(',')
    await user.type(await screen.findByLabelText('文件标签'), many)

    expect(screen.getByText('最多 20 个标签，当前 21 个')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '开始导入' })).toBeDisabled()
  })

  it('上传命中既有文档时提示没有重复入库', async () => {
    const user = userEvent.setup()
    const existing = documentFixture({ id: 3, title: '已有内容' })

    fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url === '/api/v1/documents' && init?.method === 'POST') {
        return jsonOk(envelope({ ...existing, existed: true }))
      }
      if (url === '/api/v1/documents?limit=20&offset=0') {
        return jsonOk(envelope(documentListFixture([existing])))
      }
      if (url === `/api/v1/documents/${existing.id}`) {
        return jsonOk(envelope(existing))
      }
      if (url === `/api/v1/documents/${existing.id}/chunks?limit=100&offset=0`) {
        return jsonOk(envelope(chunkList([chunkFixture()])))
      }
      return jsonOk({ code: 'NOT_FOUND', message: url }, 404)
    })

    renderApp('/knowledge')
    await screen.findByText('已有内容')

    const file = new File(['# 标题'], 'copy.md', { type: 'text/markdown' })
    await selectUploadFile(user, file)
    await user.click(await screen.findByRole('button', { name: '开始导入' }))

    expect(await screen.findByText(/已复用《已有内容》，没有重复入库/)).toBeInTheDocument()
  })
})
