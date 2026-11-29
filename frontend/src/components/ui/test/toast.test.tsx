import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { ToastProvider } from '@/components/ui/toast'
import { useToast } from '@/lib/toast'

function Trigger() {
  const notify = useToast()
  return <button onClick={() => notify('操作已完成')}>提交</button>
}

afterEach(() => vi.useRealTimers())

it('相同通知再次触发时重新计时，且只保留一条提示', () => {
  vi.useFakeTimers()
  render(<ToastProvider><Trigger /></ToastProvider>)
  const trigger = screen.getByRole('button', { name: '提交' })
  fireEvent.click(trigger)
  expect(screen.getByRole('status')).toHaveTextContent('操作已完成')

  act(() => vi.advanceTimersByTime(3_000))
  fireEvent.click(trigger)
  act(() => vi.advanceTimersByTime(3_000))
  expect(screen.getAllByRole('status')).toHaveLength(1)

  act(() => vi.advanceTimersByTime(1_200))
  expect(screen.queryByRole('status')).not.toBeInTheDocument()
})
