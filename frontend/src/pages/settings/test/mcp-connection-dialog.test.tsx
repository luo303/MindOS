import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'

import { MCPConnectionDialog } from '../mcp-connection-dialog'

it('清除已保存的 OAuth 客户端秘密时可以同时清除 Issuer', async () => {
  const user = userEvent.setup()
  const onSave = vi.fn()
  render(<MCPConnectionDialog
    connection={{
      id: 3, name: '团队服务', endpoint: 'https://tools.example.net/mcp', enabled: true, version: 2,
      auth_mode: 'oauth', oauth_client_id: 'team-app', oauth_has_client_secret: true,
      oauth_issuer: 'https://identity.example.net', oauth_status: 'authorized', has_bearer_token: false, tools: [],
    }}
    oauthAvailable working={false} error={null} onClose={vi.fn()} onSave={onSave}
  />)

  const clear = screen.getByRole('checkbox', { name: '清除已有客户端秘密' })
  const secret = screen.getByLabelText('客户端秘密（可选）')
  const issuer = screen.getByLabelText('授权服务 Issuer')
  expect(clear).not.toBeChecked()
  expect(issuer).toBeRequired()

  await user.click(clear)
  expect(secret).toBeDisabled()
  expect(issuer).not.toBeRequired()
  await user.clear(issuer)
  await user.click(clear)
  expect(secret).toBeEnabled()
  expect(issuer).toBeRequired()
  await user.click(screen.getByRole('button', { name: '保存连接' }))
  expect(onSave).not.toHaveBeenCalled()

  await user.click(clear)
  await user.click(screen.getByRole('button', { name: '保存连接' }))
  expect(onSave).toHaveBeenCalledExactlyOnceWith({
    name: '团队服务', endpoint: 'https://tools.example.net/mcp', auth_mode: 'oauth',
    oauth_client_id: 'team-app', oauth_client_secret: '', oauth_issuer: '',
  })
})
