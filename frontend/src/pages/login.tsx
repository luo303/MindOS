import { useEffect, useRef, useState, type FormEvent } from 'react'
import { Link, Navigate, useSearchParams } from 'react-router'

import { startGitHubLogin } from '@/api/auth'
import { describeError } from '@/api/errors'
import { safeNext, useGitHubStatus, useLogin, useMe } from '@/app/auth'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { useToast } from '@/lib/toast'
import { useAuthorization } from '@/lib/use-authorization'
import { AuthShell } from '@/pages/auth-shell'

const githubCallbackMessages = new Map([
  ['failed', 'GitHub 登录失败，请重试。'],
  ['registration_closed', '当前未开放注册，无法创建新的 GitHub 账号。'],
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
  const notify = useToast()

  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')

  // OAuth 回调把结果放在查询参数里：进入页面/刷新时提示一次，随后不再重复。
  const callback = params.get('github') ?? ''
  const notifiedCallback = useRef<string | null>(null)
  useEffect(() => {
    const message = githubCallbackMessages.get(callback)
    if (!message || notifiedCallback.current === callback) {
      return
    }
    notifiedCallback.current = callback
    notify(message, 'error')
  }, [callback, notify])

  // 打开 GitHub 授权页失败没有表单可落点，同样用 Toast。
  const authorizationError = authorization.error
  useEffect(() => {
    if (authorizationError) {
      notify(`GitHub 登录失败：${describeError(authorizationError)}`, 'error')
    }
  }, [authorizationError, notify])

  // 已经登录的人直接进目标页：避免"登录页闪一下再跳走"。
  if (me.data) {
    return <Navigate to={next} replace />
  }

  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (loginMutation.isPending || authorization.isPending) return
    loginMutation.mutate(
      { email, password },
      { onError: (error) => notify(`登录失败：${describeError(error)}`, 'error') },
    )
  }

  return (
    <AuthShell
      title="欢迎回来"
      subtitle="登录你的 MindOS 工作空间"
      footer={
        <>
          还没有账号？{' '}
          <Link className="text-accent underline-offset-4 hover:underline" to={'/register?next=' + encodeURIComponent(next)}>
            注册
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
          <label className="text-xs font-medium text-secondary" htmlFor="password">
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

        <Button className="w-full" type="submit" disabled={loginMutation.isPending || authorization.isPending}>
          {loginMutation.isPending ? '登录中…' : '登录'}
        </Button>
      </form>

      {github.data?.enabled === true ? (
        <>
          <div className="my-4 flex items-center gap-3">
            <div className="h-px flex-1 bg-border" />
            <span className="text-[11px] text-tertiary">或</span>
            <div className="h-px flex-1 bg-border" />
          </div>
          <Button
            className="w-full"
            variant="outline"
            type="button"
            disabled={loginMutation.isPending || authorization.isPending}
            aria-busy={authorization.isPending}
            onClick={() => authorization.start(undefined)}
          >
            使用 GitHub 登录
          </Button>
        </>
      ) : null}
    </AuthShell>
  )
}
