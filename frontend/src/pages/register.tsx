import { useState, type FormEvent } from 'react'
import { Link, Navigate, useSearchParams } from 'react-router'

import { describeError } from '@/api/errors'
import { safeNext, useMe, useRegister } from '@/app/auth'
import { useToast } from '@/lib/toast'
import { AuthShell } from '@/pages/auth-shell'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

/**
 * 注册页。
 *
 * 密码下限与服务端一致（8 字节），但**不在这里做复杂度规则**：
 * 前后端各写一套强度规则，最后一定有一边说得不一样。
 * 真正的长度校验在服务端，这里只是提前提示。
 */
export function RegisterPage() {
  const [params] = useSearchParams()
  const next = safeNext(params.get('next'))
  const me = useMe()
  const registerMutation = useRegister()
  const notify = useToast()

  const [email, setEmail] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')

  if (me.data) {
    return <Navigate to={next} replace />
  }

  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (password !== confirm) {
      notify('两次输入的密码不一致', 'error')
      return
    }
    registerMutation.mutate(
      {
        email,
        password,
        ...(displayName.trim() ? { display_name: displayName.trim() } : {}),
      },
      { onError: (error) => notify(`注册失败：${describeError(error)}`, 'error') },
    )
  }

  return (
    <AuthShell
      title="创建账号"
      subtitle="开始建立你的个人知识工作空间"
      footer={
        <>
          已有账号？{' '}
          <Link className="text-accent underline-offset-4 hover:underline" to={'/login?next=' + encodeURIComponent(next)}>
            登录
          </Link>
        </>
      }
    >
      <form className="space-y-4" onSubmit={submit}>
        <div className="space-y-1.5">
          <label className="text-xs font-medium text-secondary" htmlFor="email">
            邮箱
          </label>
          <Input
            id="email"
            type="email"
            autoComplete="email"
            required
            placeholder="you@example.com"
            value={email}
            onChange={(event) => setEmail(event.target.value)}
          />
        </div>
        <div className="space-y-1.5">
          <label className="text-xs font-medium text-secondary" htmlFor="display-name">
            昵称（可选）
          </label>
          <Input
            id="display-name"
            autoComplete="nickname"
            value={displayName}
            onChange={(event) => setDisplayName(event.target.value)}
          />
        </div>
        <div className="space-y-1.5">
          <label className="text-xs font-medium text-secondary" htmlFor="password">
            密码
          </label>
          <Input
            id="password"
            type="password"
            autoComplete="new-password"
            required
            minLength={8}
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
          <p className="text-[11px] text-tertiary">至少 8 个字符。</p>
        </div>
        <div className="space-y-1.5">
          <label className="text-xs font-medium text-secondary" htmlFor="confirm-password">
            确认密码
          </label>
          <Input
            id="confirm-password"
            type="password"
            autoComplete="new-password"
            required
            value={confirm}
            onChange={(event) => setConfirm(event.target.value)}
          />
        </div>

        <Button className="w-full" type="submit" disabled={registerMutation.isPending}>
          {registerMutation.isPending ? '创建中…' : '创建账号'}
        </Button>
      </form>
    </AuthShell>
  )
}
