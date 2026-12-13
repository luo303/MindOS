import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it } from 'vitest'

import type { AgentTrace, AskDonePayload } from '@/api/types'

import { AgentTracePanel } from '../agent-trace'
import type { Turn } from '../format'

const trace: AgentTrace = {
  rounds: 2, tool_calls: 1, elapsed_ms: 15800,
  items: [
    { kind: 'thinking', iteration: 1, source: 'reasoning', text: '先查一下知识库' },
    {
      kind: 'tool', iteration: 1, tool: 'search_knowledge', call_id: 'c1',
      arguments: '{"query":"人形机器人"}', status: 'ok', summary: '找到 2 个匹配片段', duration_ms: 320,
    },
  ],
}

const done = (awaiting = false): AskDonePayload => ({
  run_id: 1, chat_model_id: 1, prompt_tokens: 10, completion_tokens: 5, latency_ms: 1000,
  awaiting_approval: awaiting || undefined,
})

function turn(overrides: Partial<Turn> = {}): Turn {
  return { id: 'turn-1', question: '有什么资料', answer: '回答', phase: 'settled', hits: [], citations: [], ...overrides }
}

it('历史时间线默认收起，点击后展示摘要、参数与结果', async () => {
  const user = userEvent.setup()
  render(<AgentTracePanel turn={turn({ trace, done: done() })} />)
  const header = screen.getByRole('button', { name: /思考 2 轮 · 调用 1 次工具 · 耗时 15\.8s/ })
  expect(header).toHaveAttribute('aria-expanded', 'false')
  expect(screen.queryByText('先查一下知识库')).not.toBeInTheDocument()

  await user.click(header)
  expect(header).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByText('先查一下知识库')).toBeVisible()
  expect(screen.getByText('搜索知识库')).toBeVisible()
  expect(screen.getByText('完成')).toBeVisible()
  expect(screen.getByText('{"query":"人形机器人"}')).toBeVisible()
  expect(screen.getByText('找到 2 个匹配片段')).toBeVisible()
  expect(screen.getByText('320ms')).toBeVisible()

  await user.click(header)
  expect(screen.queryByText('找到 2 个匹配片段')).not.toBeInTheDocument()
})

it('流式期间默认展开，并实时显示轮次、工具与状态', () => {
  render(<AgentTracePanel turn={turn({
    phase: 'streaming', trace: undefined,
    liveTrace: {
      stats: { rounds: 1, tool_calls: 1, elapsed_ms: 900 },
      items: [
        { kind: 'thinking', iteration: 1, source: 'content', text: '我先查一下' },
        { kind: 'tool', iteration: 1, tool: 'list_todos', call_id: 'c1', status: 'running' },
      ],
    },
  })} />)
  const header = screen.getByRole('button', { name: /思考 1 轮 · 调用 1 次工具/ })
  expect(header).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByText('我先查一下')).toBeVisible()
  expect(screen.getByText('查看待办')).toBeVisible()
  expect(screen.getByText('进行中')).toBeVisible()
})

it('等待审批时在摘要旁显示等待确认', () => {
  render(<AgentTracePanel turn={turn({ trace, done: done(true) })} />)
  expect(screen.getByText('等待确认')).toBeVisible()
})

it('暂停后仍在时间线中的工具显示已暂停', async () => {
  const user = userEvent.setup()
  render(<AgentTracePanel turn={turn({
    phase: 'settled', trace: undefined,
    liveTrace: {
      stats: { rounds: 1, tool_calls: 1, elapsed_ms: 500 },
      items: [{ kind: 'tool', iteration: 1, tool: 'create_todo', call_id: 'c1', status: 'paused' }],
    },
  })} />)
  await user.click(screen.getByRole('button', { name: /思考 1 轮/ }))
  expect(screen.getByText('创建待办')).toBeVisible()
  expect(screen.getByText('已暂停')).toBeVisible()
})

it('没有过程项时不渲染区块', () => {
  const { container } = render(<AgentTracePanel turn={turn()} />)
  expect(container).toBeEmptyDOMElement()
  expect(screen.queryByLabelText('思考过程')).not.toBeInTheDocument()
})

it('外部工具显示通用动作名和连接摘要', async () => {
  const user = userEvent.setup()
  render(<AgentTracePanel turn={turn({
    trace: {
      rounds: 1, tool_calls: 1, elapsed_ms: 800,
      items: [{
        kind: 'tool', iteration: 1, tool: 'mcp_2_1', call_id: 'c9', status: 'failed',
        summary: 'GitHub · create_issue 失败：权限不足',
      }],
    },
  })} />)
  await user.click(screen.getByRole('button', { name: /思考 1 轮/ }))
  const region = screen.getByLabelText('思考过程')
  expect(within(region).getByText('调用外部 MCP 工具')).toBeVisible()
  expect(within(region).getByText('失败')).toBeVisible()
  expect(within(region).getByText('GitHub · create_issue 失败：权限不足')).toBeVisible()
})
