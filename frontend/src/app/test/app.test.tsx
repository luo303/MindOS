import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  activityFixture,
  envelope,
  jsonResponse,
  overviewStatsFixture,
  qaSeriesFixture,
} from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

// 工作台用 ECharts 画趋势图：jsdom 没有真实 canvas，测试里换成占位组件，
// 图表配置本身由 chart 组件自己的职责保证，不在路由用例里重复验证。
vi.mock('@/components/chart', () => ({ Chart: () => null }))

/** 为布局用例提供各页面首屏所需的最小响应。 */
function stubFetch() {
  vi.stubGlobal('fetch', vi.fn(async (input: string) => {
    const url = String(input)
    if (url === '/api/v1/stats/overview') return jsonResponse(envelope(overviewStatsFixture()))
    if (url.startsWith('/api/v1/stats/qa')) return jsonResponse(envelope({ series: qaSeriesFixture() }))
    if (url.startsWith('/api/v1/activity')) return jsonResponse(envelope({ items: activityFixture() }))
    if (url.startsWith('/api/v1/memories/profile')) {
      return jsonResponse(envelope({ facts: [], behavior: [] }))
    }
    if (url.startsWith('/api/v1/memory-candidates')) return jsonResponse(envelope({ items: [] }))
    if (url.startsWith('/api/v1/memory-settings')) return jsonResponse(envelope({ mode: 'auto' }))
    if (url.startsWith('/api/v1/memories')) return jsonResponse(envelope({ items: [] }))
    if (url.startsWith('/api/v1/todos')) return jsonResponse(envelope({ items: [] }))
    return jsonResponse(envelope({ items: [] }))
  }))
}

beforeEach(() => {
  stubFetch()
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('应用布局与路由', () => {
  it('工作台展示统计概览并链接到各模块', async () => {
    renderApp('/')

    expect(screen.getByRole('heading', { name: '工作台' })).toBeInTheDocument()

    const documents = (await screen.findByText('知识库文档')).closest('a')
    expect(documents).toHaveAttribute('href', '/knowledge')
    expect(within(documents as HTMLElement).getByText('12')).toBeInTheDocument()
    expect(within(documents as HTMLElement).getByText('9 篇已就绪')).toBeInTheDocument()

    expect(screen.getByText('待办事项').closest('a')).toHaveAttribute('href', '/tasks')
    expect(screen.getByText('今日完成 3')).toBeInTheDocument()
    expect(screen.getByText('长期记忆').closest('a')).toHaveAttribute('href', '/memory')
    expect(screen.getByText('2 条待确认')).toBeInTheDocument()
    expect(screen.getByText('对话', { selector: '.kpi-label' }).closest('a')).toHaveAttribute('href', '/chat')
    expect(screen.getByText('今日新增 1')).toBeInTheDocument()

    // 质量指标来自 /stats/overview，不是前端临时算的
    expect(screen.getByText('86.0%')).toBeInTheDocument()
    expect(screen.getByText('1.2s')).toBeInTheDocument()
    expect(screen.getByText('42')).toBeInTheDocument()

    // 最近活动来自 /activity
    expect(await screen.findByText('导入了《设计笔记》')).toBeInTheDocument()
  })

  it('主导航包含六个模块且顺序稳定', () => {
    renderApp('/')

    const nav = screen.getByRole('navigation', { name: '主导航' })
    const labels = within(nav)
      .getAllByRole('link')
      .map((link) => link.getAttribute('aria-label'))

    expect(labels).toEqual(['工作台', '对话', '知识库', '记忆', '待办', '设置'])
  })

  it('点击导航切换页面并标记当前项', async () => {
    const user = userEvent.setup()
    renderApp('/')

    // 只检验路由和导航高亮，不依赖记忆接口是否返回数据。
    await user.click(screen.getByRole('link', { name: '记忆' }))

    expect(screen.getByRole('heading', { name: '记忆' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '记忆' })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByRole('link', { name: '个人画像' })).toHaveAttribute('href', '/memory?tab=profile')
    expect(screen.getByRole('link', { name: '个人画像' })).toHaveAttribute('aria-current', 'page')

    await user.click(screen.getByRole('button', { name: '全部记忆' }))
    expect(screen.getByRole('region', { name: '全部记忆' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '全部记忆' })).toHaveAttribute('aria-current', 'page')
  })

  it('未知路径渲染 404 且保留导航外壳', async () => {
    const user = userEvent.setup()
    renderApp('/no-such-page')

    expect(screen.getByRole('heading', { name: '页面不存在' })).toBeInTheDocument()
    expect(screen.getByRole('navigation', { name: '主导航' })).toBeInTheDocument()

    await user.click(screen.getByRole('link', { name: '返回工作台' }))
    expect(screen.getByRole('heading', { name: '工作台' })).toBeInTheDocument()
  })

  it('能直接进入待办页', async () => {
    renderApp('/tasks')

    expect(await screen.findByRole('heading', { name: '待办' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '新建待办' })).toBeInTheDocument()
  })
})
