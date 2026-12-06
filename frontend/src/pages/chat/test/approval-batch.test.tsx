import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'

import type { Approval } from '@/api/approvals'
import { ApprovalBatchPanel, MCPApprovalDetails } from '../approval-batch'

it('支持切换和回改，所有决定齐全后才一次提交', async () => {
  const item: Approval = {
    id: 11, batch_id: 7, batch_position: 1, batch_size: 2, batch_status: 'pending',
    status: 'pending', tool_name: 'create_todo', summary: '创建第一项', arguments: { title: '第一项' },
    expires_at: '', result: {}, created_at: '', updated_at: '',
  }
  const onSubmit = vi.fn()
  const user = userEvent.setup()
  render(<ApprovalBatchPanel items={[item, { ...item, id: 12, batch_position: 2, summary: '创建第二项' }]}
    deciding={false} error="" onSubmit={onSubmit} />)

  const submit = screen.getByRole('button', { name: '提交审批并继续' })
  expect(submit).toBeDisabled()
  expect(screen.getByRole('button', { name: '上一项' })).toBeDisabled()
  await user.click(screen.getByRole('button', { name: '批准' }))
  expect(submit).toBeDisabled()
  expect(screen.getByText('创建第二项')).toBeVisible()
  await user.click(screen.getByRole('button', { name: '拒绝' }))
  expect(onSubmit).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: '上一项' }))
  await user.click(screen.getByRole('button', { name: '拒绝' }))
  await user.click(submit)
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith([
    { approval_id: 11, decision: 'reject' }, { approval_id: 12, decision: 'reject' },
  ])
})
it('显示外部操作的精确参数和未知结果，不建议重试', () => {
  render(<MCPApprovalDetails item={{
    id: 31, status: 'unknown', tool_name: 'mcp_3_1', summary: '发消息', arguments: {},
    mcp_target: { connection_name: '团队工具', endpoint: 'https://example.net/mcp', tool_name: 'send' },
    mcp_arguments: '{"id":9007199254740993}',
    expires_at: '', result: {}, created_at: '', updated_at: '',
  }} />)
  expect(screen.getByText('{"id":9007199254740993}')).toBeVisible()
  expect(screen.getByText(/结果未知，请到目标系统核对/)).toBeVisible()
  expect(screen.queryByRole('button', { name: '重试' })).toBeNull()
})
