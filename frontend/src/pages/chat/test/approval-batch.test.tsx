import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'

import type { Approval } from '@/api/approvals'
import { ApprovalBatchPanel } from '../approval-batch'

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
