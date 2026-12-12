import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { authUserFixture, envelope, jsonResponse } from '@/test/fixtures'
import { renderApp } from '@/test/render-app'

// 登录成功后跳到工作台会挂载 ECharts；jsdom 没有 canvas，替换为占位组件。
vi.mock('@/components/chart', () => ({ Chart: () => null }))

const fetchMock = vi.fn()

beforeEach(() => {
  vi.stubGlobal('fetch', fetchMock)
})

afterEach(() => {
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

function jsonOk(body: unknown, status = 200) {
  return Promise.resolve(jsonResponse(body, status))
}

describe('登录、注册与路由守卫', () => {
  it('使用 GitHub 登录时通过浏览器打开授权地址', async () => {
    const user = userEvent.setup()
    const assign = vi.fn()
    vi.stubGlobal('location', { assign })
    const authorizationUrl = 'https://github.com/login/oauth/authorize'
    fetchMock.mockImplementation((url: string, init?: RequestInit) => {
      if (url.endsWith('/auth/github')) return jsonOk(envelope({ enabled: true }))
      if (url.endsWith('/auth/github/start') && init?.method === 'POST') {
        return jsonOk(envelope({ authorization_url: authorizationUrl }))
      }
      return Promise.reject(new Error('unexpected request: ' + url))
    })

    renderApp('/login?next=%2Fmemory', { user: null })
    await user.click(await screen.findByRole('button', { name: '使用 GitHub 登录' }))
    expect(fetchMock).toHaveBeenCalledWith('/api/v1/auth/github/start', expect.objectContaining({ method: 'POST', body: undefined }))
    expect(assign).toHaveBeenCalledExactlyOnceWith(authorizationUrl)
  })

  it.each([
    ['failed', 'GitHub 登录失败'],
    ['registration_closed', '当前未开放注册，无法创建新的 GitHub 账号。'],
  ])('GitHub 登录回调显示错误（%s）后仍可登录', async (code, message) => {
    fetchMock.mockImplementation(() => jsonOk(envelope({ enabled: true })))

    renderApp(`/login?github=${code}`, { user: null })

    expect(await screen.findByRole('alert')).toHaveTextContent(message)
    expect(screen.getByRole('button', { name: '登录' })).toBeEnabled()
    expect(await screen.findByRole('button', { name: '使用 GitHub 登录' })).toBeEnabled()
  })

  it('GitHub 登录入口返回无效授权地址时显示错误', async () => {
    const user = userEvent.setup()
    const assign = vi.fn()
    vi.stubGlobal('location', { assign })
    fetchMock.mockImplementation((url: string, init?: RequestInit) => {
      if (url.endsWith('/auth/github')) return jsonOk(envelope({ enabled: true }))
      if (url.endsWith('/auth/github/start') && init?.method === 'POST') {
        return jsonOk(envelope({ authorization_url: '/invalid-authorization' }))
      }
      return Promise.reject(new Error('unexpected request: ' + url))
    })

    renderApp('/login', { user: null })
    await user.click(await screen.findByRole('button', { name: '使用 GitHub 登录' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('无法打开授权页面')
    expect(assign).not.toHaveBeenCalled()
  })

  it('未登录访问受保护页面时跳到登录页', async () => {
    renderApp('/memory', { user: null })

    expect(await screen.findByRole('heading', { name: '欢迎回来' })).toBeInTheDocument()
    expect(screen.getByLabelText('邮箱')).toBeInTheDocument()
    expect(screen.getByLabelText('密码')).toBeInTheDocument()
  })

  it('登录成功后回到原来要去的页面', async () => {
    const user = userEvent.setup()
    fetchMock.mockImplementation((input: unknown, init?: RequestInit) => {
      const url = String(input)
      if (url === '/api/v1/auth/login' && init?.method === 'POST') {
        return jsonOk(envelope({ user: authUserFixture, expires_at: '2026-12-17T00:00:00Z' }))
      }
      return Promise.reject(new Error('unexpected request: ' + url))
    })

    renderApp('/memory', { user: null })
    await user.type(screen.getByLabelText('邮箱'), 'alice@example.com')
    await user.type(screen.getByLabelText('密码'), 'password-123')
    await user.click(screen.getByRole('button', { name: '登录' }))

    // next=/memory 生效：不是回工作台，而是回到用户原本想看的页面。
    expect(await screen.findByRole('heading', { name: '记忆' })).toBeInTheDocument()
  })

  it('登录失败显示后端给的文案', async () => {
    const user = userEvent.setup()
    fetchMock.mockImplementation((url: string) => url.endsWith('/auth/github')
      ? jsonOk(envelope({ enabled: false }))
      : jsonOk({ code: 'AUTH_INVALID_CREDENTIALS', message: '邮箱或密码不正确', request_id: 'r1' }, 401))

    renderApp('/login', { user: null })
    await user.type(screen.getByLabelText('邮箱'), 'alice@example.com')
    await user.type(screen.getByLabelText('密码'), 'wrong-password')
    await user.click(screen.getByRole('button', { name: '登录' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('邮箱或密码不正确')
    expect(screen.queryByRole('button', { name: '使用 GitHub 登录' })).not.toBeInTheDocument()
  })

  it('已登录时访问登录页直接进入工作台', async () => {
    renderApp('/login')

    expect(await screen.findByRole('heading', { name: '工作台' })).toBeInTheDocument()
  })

  it('注册成功即登录并进入应用', async () => {
    const user = userEvent.setup()
    fetchMock.mockImplementation((input: unknown, init?: RequestInit) => {
      const url = String(input)
      if (url === '/api/v1/auth/register' && init?.method === 'POST') {
        return jsonOk(envelope({ user: authUserFixture, expires_at: '2026-12-17T00:00:00Z' }), 201)
      }
      return Promise.reject(new Error('unexpected request: ' + url))
    })

    renderApp('/register', { user: null })
    await user.type(screen.getByLabelText('邮箱'), 'alice@example.com')
    await user.type(screen.getByLabelText('密码'), 'password-123')
    await user.type(screen.getByLabelText('确认密码'), 'password-123')
    await user.click(screen.getByRole('button', { name: '创建账号' }))

    expect(await screen.findByRole('heading', { name: '工作台' })).toBeInTheDocument()
  })

  it('两次密码不一致时不发请求', async () => {
    const user = userEvent.setup()
    renderApp('/register', { user: null })

    await user.type(screen.getByLabelText('邮箱'), 'alice@example.com')
    await user.type(screen.getByLabelText('密码'), 'password-123')
    await user.type(screen.getByLabelText('确认密码'), 'password-456')
    await user.click(screen.getByRole('button', { name: '创建账号' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('两次输入的密码不一致')
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('退出登录后回到登录页', async () => {
    const user = userEvent.setup()
    fetchMock.mockResolvedValue(jsonResponse(envelope({ logged_out: true })))

    renderApp('/')
    await user.click(screen.getByRole('button', { name: '退出登录' }))

    expect(await screen.findByRole('heading', { name: '欢迎回来' })).toBeInTheDocument()
  })

  it('侧栏展示当前账号，并可在深浅色之间切换', async () => {
    const user = userEvent.setup()
    fetchMock.mockResolvedValue(jsonResponse(envelope({})))
    renderApp('/')

    expect(screen.getByText('Alice')).toBeInTheDocument()

    // ThemeProvider 默认深色，按钮提示的是"切到亮色"
    await user.click(await screen.findByRole('button', { name: '切换到亮色' }))
    expect(localStorage.getItem('mindos.theme')).toBe('light')
    expect(document.documentElement).toHaveClass('light')
    expect(screen.getByRole('button', { name: '切换到深色' })).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: '切换到深色' }))
    expect(document.documentElement).not.toHaveClass('light')
  })
})
