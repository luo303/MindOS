import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { Button } from '../button'

describe('按钮', () => {
  it('默认 type="button"，避免在表单里误提交', () => {
    render(<Button>保存</Button>)

    expect(screen.getByRole('button', { name: '保存' })).toHaveAttribute('type', 'button')
  })

  it('显式传入的 type 会被保留', () => {
    render(<Button type="submit">提交</Button>)

    expect(screen.getByRole('button', { name: '提交' })).toHaveAttribute('type', 'submit')
  })

  it('点击触发回调，禁用时不再触发', async () => {
    const user = userEvent.setup()
    const onClick = vi.fn()
    const { rerender } = render(<Button onClick={onClick}>新对话</Button>)

    await user.click(screen.getByRole('button', { name: '新对话' }))
    expect(onClick).toHaveBeenCalledTimes(1)

    rerender(<Button onClick={onClick} disabled>新对话</Button>)
    await user.click(screen.getByRole('button', { name: '新对话' }))
    expect(onClick).toHaveBeenCalledTimes(1)
  })
})
