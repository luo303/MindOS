import { useState, type FormEvent } from 'react'
import { Link, Navigate, useSearchParams } from 'react-router'

import { startGitHubLogin } from '@/api/auth'
import { describeError } from '@/api/errors'
import { safeNext, useGitHubStatus, useLogin, useMe } from '@/app/auth'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useAuthorization } from '@/lib/use-authorization'
import { AuthShell } from '@/pages/auth-shell'

const githubCallbackMessages = new Map([
  ['failed', 'GitHub 登录失败，请重试或使用密码登录。'],
  ['email_taken', '此邮箱已关联 MindOS 账号。请先登录已有账号，再到设置绑定 GitHub。'],
  ['registration_closed', '当前未开放注册。已有账号可登录后在设置中绑定 GitHub。'],
])

/**
 * 登录页。
 *
 * 表单用受控组件手写校验，不引入表单库：这里只有两个字段，
 * 引一个依赖换来的只是多一层概念。
 */
export function LoginPage() {
  const [params] = useSearchParams()
  const next = safeNext(params.get('next'))
  const me = useMe()
  const loginMutation = useLogin()
  const github = useGitHubStatus(!me.data)
  const authorization = useAuthorization(startGitHubLogin)
  const githubError = authorization.error
    ? describeError(authorization.error)
    : githubCallbackMessages.get(params.get('github') ?? '')

  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')

  // 已经登录的人直接进目标页：避免"登录页闪一下再跳走"。
  if (me.data) {
    return <Navigate to={next} replace />
  }

  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (loginMutation.isPending || authorization.isPending) return
    loginMutation.mutate({ email, password })
  }

  return (
    <AuthShell
      title="登录"
      footer={
        <>
          还没有账号？
          <Link className="text-foreground underline-offset-4 hover:underline" to={'/register?next=' + encodeURIComponent(next)}>
            注册
          </Link>
        </>
      }
    >
      <form className="space-y-4" onSubmit={submit}>
        <div className="space-y-1.5">
          <label className="text-sm font-medium" htmlFor="email">
            邮箱
          </label>
          <Input
            id="email"
            type="email"
            autoComplete="email"
            required
            value={email}
            onChange={(event) => setEmail(event.target.value)}
          />
        </div>
        <div className="space-y-1.5">
          <label className="text-sm font-medium" htmlFor="password">
            密码
          </label>
          <Input
            id="password"
            type="password"
            autoComplete="current-password"
            required
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
        </div>

        {loginMutation.error ? (
          <p className="text-destructive text-sm" role="alert">
            {describeError(loginMutation.error)}
          </p>
        ) : null}

        <Button className="w-full" type="submit" disabled={loginMutation.isPending || authorization.isPending}>
          {loginMutation.isPending ? '登录中…' : '登录'}
        </Button>
      </form>
      {githubError ? <Alert className="mt-4">{githubError}</Alert> : null}
      {github.data?.enabled === true ? (
        <Button className="mt-3 w-full" variant="outline" type="button"
          disabled={loginMutation.isPending || authorization.isPending} aria-busy={authorization.isPending}
          onClick={() => authorization.start(undefined)}>
          使用 GitHub 登录
        </Button>
      ) : null}
    </AuthShell>
  )
}
