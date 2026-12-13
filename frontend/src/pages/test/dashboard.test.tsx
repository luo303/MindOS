import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  activityFixture,
  envelope,
  jsonResponse,
  overviewStatsFixture,
  qaSeriesFixture,
} from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

// jsdom 不实现 canvas；工作台用例关注数据编排，不重复测试 ECharts 渲染。
vi.mock('@/components/chart', () => ({ Chart: () => null }))

afterEach(() => vi.unstubAllGlobals())

describe('工作台', () => {
  it('汇总知识、待办、记忆、对话与问答质量，并展示活动流', async () => {
    const fetchMock = vi.fn(async (input: string) => {
      const url = String(input)
      if (url === '/api/v1/stats/overview') return jsonResponse(envelope(overviewStatsFixture()))
      if (url.startsWith('/api/v1/stats/qa')) return jsonResponse(envelope({ series: qaSeriesFixture() }))
      if (url.startsWith('/api/v1/activity')) return jsonResponse(envelope({ items: activityFixture() }))
      throw new Error(`unexpected request: ${url}`)
    })
    vi.stubGlobal('fetch', fetchMock)
    renderApp('/')

    expect(screen.getByRole('heading', { name: '工作台' })).toBeInTheDocument()

    // 回归：根节点必须撑满主内容区，内容区才是滚动容器；
    // 否则 .main-content 的 overflow: hidden 会裁掉底部「最近活动」。
    const root = screen.getByRole('heading', { name: '工作台' }).closest('.page-enter') as HTMLElement
    expect(root).toHaveClass('h-full', 'min-h-0', 'flex', 'flex-col')
    expect(root.querySelector('.overflow-y-auto')).toHaveClass('min-h-0', 'flex-1')

    // KPI 数值来自 /stats/overview；待办卡片展示 open + in_progress。
    const documentsCard = (await screen.findByText('知识库文档')).closest('a') as HTMLElement
    expect(within(documentsCard).getByText('12')).toBeInTheDocument()
    expect(within(documentsCard).getByText('9 篇已就绪')).toBeInTheDocument()
    const todosCard = screen.getByText('待办事项').closest('a') as HTMLElement
    expect(within(todosCard).getByText('6')).toBeInTheDocument()
    expect(within(todosCard).getByText('今日完成 3')).toBeInTheDocument()
    const memoriesCard = screen.getByText('长期记忆').closest('a') as HTMLElement
    expect(within(memoriesCard).getByText('7')).toBeInTheDocument()
    expect(within(memoriesCard).getByText('2 条待确认')).toBeInTheDocument()
    const conversationsCard = screen.getByText('对话', { selector: '.kpi-label' }).closest('a') as HTMLElement
    expect(within(conversationsCard).getByText('5')).toBeInTheDocument()
    expect(within(conversationsCard).getByText('今日新增 1')).toBeInTheDocument()

    // 质量指标：毫秒超过 1 秒时换算成秒；总尝试数减去三种裁决得到未完成数。
    expect(screen.getByText('86.0%')).toBeInTheDocument()
    expect(screen.getByText('1.2s')).toBeInTheDocument()
    expect(screen.getByText('42')).toBeInTheDocument()
    expect(screen.getByText('35')).toBeInTheDocument()

    // 趋势与活动分别走独立接口
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/stats/qa?days=14', expect.objectContaining({ method: 'GET' }))
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/activity?limit=20', expect.objectContaining({ method: 'GET' }))
    expect(await screen.findByText('导入了《设计笔记》')).toBeInTheDocument()
    expect(screen.getByText('完成了「整理笔记」')).toBeInTheDocument()
  })

  it('概览加载失败时保留页头，重试后恢复正常', async () => {
    const user = userEvent.setup()
    const overview = vi.fn()
      .mockResolvedValueOnce(jsonResponse({ code: 'INTERNAL', message: '数据库暂不可用', request_id: 'stats-retry' }, 500))
      .mockResolvedValueOnce(jsonResponse(envelope(overviewStatsFixture())))
    vi.stubGlobal('fetch', vi.fn(async (input: string) => {
      const url = String(input)
      if (url === '/api/v1/stats/overview') return overview()
      if (url.startsWith('/api/v1/stats/qa')) return jsonResponse(envelope({ series: [] }))
      if (url.startsWith('/api/v1/activity')) return jsonResponse(envelope({ items: [] }))
      throw new Error(`unexpected request: ${url}`)
    }))
    renderApp('/')

    // 失败只影响内容区，页头与导航仍在，用户可以离开或重试。
    expect(screen.getByRole('heading', { name: '工作台' })).toBeInTheDocument()
    expect(await screen.findByRole('alert')).toHaveTextContent('数据库暂不可用')
    expect(screen.getByText('读取工作台数据失败')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: '重试' }))
    expect(await screen.findByText('知识库文档')).toBeInTheDocument()
    expect(screen.queryByText('读取工作台数据失败')).not.toBeInTheDocument()
    expect(screen.getByText('暂无活动记录')).toBeInTheDocument()
  })
})
