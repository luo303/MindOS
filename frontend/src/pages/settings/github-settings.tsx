import { useQuery } from '@tanstack/react-query'
import { useSearchParams } from 'react-router'

import { authQueryKeys, fetchGitHubLink, startGitHubLink } from '@/api/auth'
import { describeError } from '@/api/errors'
import { useGitHubStatus } from '@/app/auth'
import { StatusPill } from '@/components/status-pill'
import { Alert } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { useAuthorization } from '@/lib/use-authorization'

export function GitHubSettingsCard() {
  const [params] = useSearchParams()
  const callback = params.get('github')
  const github = useGitHubStatus()
  const enabled = github.data?.enabled === true
  const link = useQuery({
    queryKey: authQueryKeys.githubLink,
    queryFn: ({ signal }) => fetchGitHubLink(signal),
    enabled,
  })
  const authorization = useAuthorization(startGitHubLink)
  if (!enabled) return null

  return (
    <section aria-labelledby="github-heading" className="glass-surface space-y-3 p-4 sm:p-6">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="github-heading" className="font-semibold">GitHub 账号</h2>
        {link.isSuccess ? (
          link.data.linked ? (
            <div role="status"><StatusPill tone="ok">{callback === 'linked' ? '绑定成功' : '已绑定'}</StatusPill></div>
          ) : (
            <Button size="sm" variant="outline" disabled={authorization.isPending} aria-busy={authorization.isPending}
              onClick={() => authorization.start(undefined)}>绑定 GitHub</Button>
          )
        ) : null}
      </header>
      {authorization.error ? <Alert>{describeError(authorization.error)}</Alert>
        : callback === 'failed' ? <Alert>GitHub 绑定失败，请重试。</Alert> : null}
      {link.isPending ? <p className="text-muted-foreground text-sm">读取绑定状态…</p> : null}
      {link.isError ? (
        <Alert>
          {describeError(link.error)}
          <Button size="sm" variant="ghost" disabled={link.isFetching} onClick={() => void link.refetch()}>重试</Button>
        </Alert>
      ) : null}
    </section>
  )
}
