import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import type { MCPConnection } from '@/api/types'
import { MCPPicker } from '@/pages/chat/mcp-picker'

const connection: MCPConnection = {
  id: 8,
  name: '工单服务',
  endpoint: 'https://example.net/mcp',
  enabled: true,
  version: 2,
  has_bearer_token: true,
  tools: [],
}

test('外部连接默认未选，只有显式选择才加入本轮', async () => {
  const onChange = vi.fn()
  const user = userEvent.setup()
  render(<MCPPicker connections={[connection]} selected={[]} onChange={onChange} disabled={false} />)
  await user.click(screen.getByRole('button', { name: 'MCP 工具' }))
  const dialog = screen.getByRole('dialog', { name: '选择本轮 MCP 工具' })
  const box = within(dialog).getByRole('checkbox', { name: '工单服务' })
  expect(box).not.toBeChecked()
  expect(dialog).toHaveTextContent('https://example.net/mcp')
  expect(dialog).toHaveTextContent('工具参数会发送')
  await user.click(box)
  expect(onChange).toHaveBeenCalledWith([8])
})
