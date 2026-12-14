import { expect, it } from 'vitest'

import type { AgentTrace } from '@/api/types'

import { applyAgentStatus, pauseTrace, settleTrace, traceView } from '../agent-progress'
import type { Turn } from '../format'

function turn(overrides: Partial<Turn> = {}): Turn {
  return { id: 'turn-1', question: '有哪些待办', answer: '', phase: 'streaming', hits: [], citations: [], ...overrides }
}

const stats = (rounds: number, toolCalls: number, elapsed: number) => ({
  rounds, tool_calls: toolCalls, elapsed_ms: elapsed,
})

const snapshot: AgentTrace = {
  rounds: 2, tool_calls: 1, elapsed_ms: 3200,
  items: [
    { kind: 'thinking', iteration: 1, source: 'reasoning', text: '先查待办' },
    { kind: 'tool', iteration: 1, tool: 'list_todos', call_id: 'c1', status: 'ok', summary: '没有待办', duration_ms: 120 },
  ],
}

it('工具前的正文随 thinking 事件移入时间线，正文回到空前缀', () => {
  const next = applyAgentStatus(turn({ answer: '我先查一下待办。' }), {
    kind: 'thinking', iteration: 1, source: 'content', text: '我先查一下待办。', stats: stats(1, 0, 600),
  })
  expect(next.answer).toBe('')
  expect(next.liveTrace?.items).toEqual([
    { kind: 'thinking', iteration: 1, source: 'content', text: '我先查一下待办。' },
  ])
  expect(next.liveTrace?.stats).toEqual(stats(1, 0, 600))
  expect(next.writing).toBe(false)
})

it('reasoning 事件只追加时间线，不改动正文', () => {
  const next = applyAgentStatus(turn({ answer: '已有正文' }), {
    kind: 'thinking', iteration: 1, source: 'reasoning', text: '想一想',
  })
  expect(next.answer).toBe('已有正文')
  expect(next.liveTrace?.items[0]).toMatchObject({ kind: 'thinking', source: 'reasoning', text: '想一想' })
})

it('reasoning 增量逐块合并，整段事件覆盖临时项，done.trace 最终为准', () => {
  let next = applyAgentStatus(turn(), { kind: 'thinking_delta', iteration: 1, source: 'reasoning', text: '先核对', stats: stats(1, 0, 100) })
  expect(next.liveTrace?.items).toEqual([
    { kind: 'thinking', iteration: 1, source: 'reasoning', text: '先核对' },
  ])
  expect(next.liveTrace?.stats).toEqual(stats(1, 0, 100))
  next = applyAgentStatus(next, { kind: 'thinking_delta', iteration: 1, source: 'reasoning', text: '再复核', stats: stats(1, 0, 200) })
  expect(next.liveTrace?.items).toEqual([
    { kind: 'thinking', iteration: 1, source: 'reasoning', text: '先核对再复核' },
  ])
  next = applyAgentStatus(next, { kind: 'thinking', iteration: 1, source: 'reasoning', text: '先核对再复核。' })
  expect(next.liveTrace?.items).toEqual([
    { kind: 'thinking', iteration: 1, source: 'reasoning', text: '先核对再复核。' },
  ])
  const settled = settleTrace(next, { rounds: 1, tool_calls: 0, elapsed_ms: 300, items: [
    { kind: 'thinking', iteration: 1, source: 'reasoning', text: '先核对再复核。' },
  ] })
  expect(settled.trace?.items).toHaveLength(1)
  expect(settled.liveTrace).toBeUndefined()
})

it('不同轮次和来源的 reasoning 增量分别成项，content 正文增量不进时间线', () => {
  let next = applyAgentStatus(turn(), { kind: 'thinking_delta', iteration: 1, source: 'reasoning', text: '第一轮' })
  next = applyAgentStatus(next, { kind: 'thinking_delta', iteration: 2, source: 'reasoning', text: '第二轮' })
  next = applyAgentStatus(next, { kind: 'thinking_delta', iteration: 1, source: 'content', text: '正文说明' })
  expect(next.liveTrace?.items).toEqual([
    { kind: 'thinking', iteration: 1, source: 'reasoning', text: '第一轮' },
    { kind: 'thinking', iteration: 2, source: 'reasoning', text: '第二轮' },
  ])
})

it('空白 reasoning 增量不生成时间线项', () => {
  const base = turn()
  const next = applyAgentStatus(base, { kind: 'thinking_delta', iteration: 1, source: 'reasoning', text: ' \n' })
  expect(next).toBe(base)
})

it('保留同轮思考片段之间独立到达的空格和换行', () => {
  const first = applyAgentStatus(turn(), { kind: 'thinking_delta', iteration: 1, source: 'reasoning', text: 'First' })
  const space = applyAgentStatus(first, { kind: 'thinking_delta', iteration: 1, source: 'reasoning', text: ' ' })
  const second = applyAgentStatus(space, { kind: 'thinking_delta', iteration: 1, source: 'reasoning', text: 'step' })
  const line = applyAgentStatus(second, { kind: 'thinking_delta', iteration: 1, source: 'reasoning', text: '\n' })
  const next = applyAgentStatus(line, { kind: 'thinking_delta', iteration: 1, source: 'reasoning', text: 'Next step' })
  expect(next.liveTrace?.items).toEqual([
    { kind: 'thinking', iteration: 1, source: 'reasoning', text: 'First step\nNext step' },
  ])
})

it('工具开始与结束按 call_id 合并，并保留开始事件里的参数预览', () => {
  const started = applyAgentStatus(turn(), {
    kind: 'tool_started', tool: 'search_knowledge', call_id: 'c1', iteration: 1,
    arguments: '{"query":"机器人"}', stats: stats(1, 1, 700),
  })
  expect(started.writing).toBe(false)
  expect(started.liveTrace?.items).toHaveLength(1)
  expect(started.liveTrace?.items[0]).toMatchObject({ status: 'running', arguments: '{"query":"机器人"}' })

  const ended = applyAgentStatus(started, {
    kind: 'tool_ended', tool: 'search_knowledge', call_id: 'c1', iteration: 1,
    status: 'ok', summary: '找到 2 个匹配片段', duration_ms: 320, stats: stats(1, 1, 900),
  })
  expect(ended.liveTrace?.items).toHaveLength(1)
  expect(ended.liveTrace?.items[0]).toMatchObject({
    status: 'ok', summary: '找到 2 个匹配片段', duration_ms: 320, arguments: '{"query":"机器人"}',
  })
  expect(ended.liveTrace?.stats).toEqual(stats(1, 1, 900))
})

it('重复的 tool_started 不会插入第二条', () => {
  const event = { kind: 'tool_started' as const, tool: 'list_todos', call_id: 'c1' }
  const once = applyAgentStatus(turn(), event)
  const twice = applyAgentStatus(once, event)
  expect(twice.liveTrace?.items).toHaveLength(1)
  expect(twice).toBe(once)
})

it('done.trace 覆盖 live 累积并清空 live', () => {
  const live = applyAgentStatus(turn({ trace: snapshot }), {
    kind: 'thinking', iteration: 2, source: 'reasoning', text: '再确认一下',
  })
  expect(live.liveTrace?.items).toHaveLength(3)
  const settled = settleTrace(live, snapshot)
  expect(settled.trace).toEqual(snapshot)
  expect(settled.liveTrace).toBeUndefined()
})

it('旧后端没有 done.trace 时把 live 累积固化为快照', () => {
  const live = applyAgentStatus(
    applyAgentStatus(turn(), { kind: 'thinking', iteration: 1, source: 'reasoning', text: '先查' }),
    { kind: 'tool_started', tool: 'list_todos', call_id: 'c1', iteration: 1, stats: stats(1, 1, 500) },
  )
  const settled = settleTrace(live)
  expect(settled.liveTrace).toBeUndefined()
  expect(settled.trace).toMatchObject({ rounds: 1, tool_calls: 1, elapsed_ms: 500 })
  expect(settled.trace?.items).toHaveLength(2)
})

it('暂停把进行中的工具标记为已暂停', () => {
  const started = applyAgentStatus(turn(), { kind: 'tool_started', tool: 'create_todo', call_id: 'c1', iteration: 1 })
  expect(pauseTrace(started).liveTrace?.items[0].status).toBe('paused')
  const resumed = settleTrace(started)
  expect(pauseTrace(resumed).trace?.items[0].status).toBe('paused')
})

it('没有过程项时 traceView 返回 null', () => {
  expect(traceView(turn())).toBeNull()
  expect(traceView(turn({ trace: { rounds: 1, tool_calls: 0, elapsed_ms: 0, items: [] } }))).toBeNull()
})
