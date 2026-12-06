import type { AgentStatus } from '@/api/types'

import type { Turn } from './format'

export function applyAgentStatus(turn: Turn, event: AgentStatus): Turn {
  if (!event.call_id || !event.tool) return turn
  const steps = turn.toolSteps ?? []
  const index = steps.findIndex((step) => step.callId === event.call_id && step.tool === event.tool && step.state !== 'ended')
  if (event.kind === 'tool_started') {
    return {
      ...turn,
      writing: false,
      toolSteps: index < 0
        ? [...steps, { callId: event.call_id, tool: event.tool, state: 'running' }]
        : steps.map((step, position) => position === index ? { ...step, state: 'running' } : step),
    }
  }
  if (event.kind === 'tool_ended' && index >= 0) {
    return { ...turn, toolSteps: steps.map((step, position) => position === index ? { ...step, state: 'ended' } : step) }
  }
  return turn
}

export function pauseToolSteps(turn: Turn): Turn {
  return {
    ...turn,
    toolSteps: turn.toolSteps?.map((step) => step.state === 'running' ? { ...step, state: 'paused' } : step),
  }
}

const toolLabels: Readonly<Record<string, string>> = {
  search_memory: '查找相关记忆',
  search_knowledge: '搜索知识库',
  query_knowledge: '查询知识库信息',
  list_todos: '查看待办',
  create_todo: '创建待办',
  update_todo: '修改待办',
  delete_todo: '删除待办',
}

export function toolLabel(tool: string): string {
  if (tool.startsWith('mcp_')) return '调用外部 MCP 工具'
  return Object.hasOwn(toolLabels, tool) ? toolLabels[tool] : '调用工具'
}
