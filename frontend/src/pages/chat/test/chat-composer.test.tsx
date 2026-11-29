import { fireEvent, render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'

import { ChatComposer } from '../chat-composer'

it('允许发送 4000 字的长消息', () => {
  const onSubmit = vi.fn()
  render(<ChatComposer onSubmit={onSubmit} pending={false} disabled={false} />)
  const input = screen.getByRole('textbox', { name: '输入问题' })
  expect(input).toHaveAttribute('maxlength', '4000')

  const message = '问'.repeat(4000)
  fireEvent.input(input, { target: { value: message } })
  fireEvent.click(screen.getByRole('button', { name: '发送' }))
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith(message)
})
