import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { envelope, jsonResponse } from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

afterEach(() => vi.unstubAllGlobals())

it('新增记忆的抽屉与遮罩脱离页面滚动容器，表单铺满内容区', async () => {
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (url.endsWith('/memory-settings')) return jsonResponse(envelope({ mode: 'auto', conversation_off: false }))
    if (url.endsWith('/memories/profile')) return jsonResponse(envelope({ facts: [], behavior: [] }))
    return jsonResponse(envelope({ items: [] }))
  }))
  const { container } = renderApp('/memory')
  await userEvent.setup().click(screen.getByRole('button', { name: '新增记忆' }))
  const drawer = screen.getByRole('dialog', { name: '新增记忆' })
  const overlay = drawer.parentElement as HTMLElement
  expect(overlay.parentElement).toBe(document.body)
  expect(container).not.toContainElement(drawer)
  expect(overlay).toHaveClass('fixed', 'inset-0')
  expect(within(drawer).getByRole('form', { name: '新增记忆' })).toHaveClass('h-full', 'w-full')
  fireEvent.mouseDown(overlay)
  expect(drawer).not.toBeInTheDocument()
})

it('可以在待确认列表保存建议，并在记忆列表显示生效值', async () => {
  let accepted = false
  const candidate = {
    id: 1, conversation_id: 2, message_id: 3, key: 'code_example_language',
    value: '使用 Go 开发个人项目', evidence: '我最近在用 Go 开发个人项目', base_version: 0,
    category: 'project', scope: '', expires_at: null, pinned: false, action: 'create',
  }
  const fetcher = vi.fn(async (input: string, init?: RequestInit) => {
    if (input.endsWith('/memory-candidates/1/decision')) {
      expect(init?.body).toBe(JSON.stringify({ decision: 'accept' }))
      accepted = true
      return jsonResponse(envelope({ decision: 'accept' }))
    }
    if (input.endsWith('/memory-candidates')) {
      return jsonResponse(envelope({ items: accepted ? [] : [candidate] }))
    }
    if (input.endsWith('/memories')) {
      return jsonResponse(envelope({ items: accepted ? [{ ...candidate, status: 'active', version: 1 }] : [] }))
    }
    if (input.endsWith('/memories/profile')) {
      return jsonResponse(envelope({ facts: [{ id: 12, text: '掌握 TypeScript' }], behavior: [{ id: 13, text: '偏好简短回复' }] }))
    }
    if (input.endsWith('/memory-settings')) return jsonResponse(envelope({ mode: 'auto', conversation_off: false }))
    throw new Error(`unexpected request: ${input}`)
  })
  vi.stubGlobal('fetch', fetcher)
  renderApp('/memory')
  expect(await screen.findByText('自动记忆')).toBeInTheDocument()
  expect(await screen.findByText('掌握 TypeScript')).toBeInTheDocument()
  expect(screen.getByText('偏好简短回复')).toBeInTheDocument()
  await userEvent.setup().click(screen.getByRole('button', { name: /待确认/ }))
  expect(await screen.findByText('我最近在用 Go 开发个人项目')).toBeInTheDocument()
  await userEvent.setup().click(screen.getByRole('button', { name: '保存为记忆' }))
  expect(await screen.findByRole('status')).toHaveTextContent('已保存为记忆')
  await waitFor(() => expect(screen.queryByText('我最近在用 Go 开发个人项目')).not.toBeInTheDocument())
  await userEvent.setup().click(screen.getByRole('button', { name: /全部记忆/ }))
  expect(await screen.findByText('使用 Go 开发个人项目')).toBeInTheDocument()
})
