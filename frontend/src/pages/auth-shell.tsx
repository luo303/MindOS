import type { ReactNode } from 'react'

/**
 * 登录/注册页的公共外壳。
 *
 * 左侧品牌叙事，右侧表单。深色优先，细网格背景 + 靛蓝光晕，
 * 与产品内部的 Linear 风格保持一致。
 */
export function AuthShell({
  title,
  subtitle,
  children,
  footer,
}: {
  title: string
  subtitle?: string
  children: ReactNode
  footer: ReactNode
}) {
  return (
    <main className="flex min-h-full bg-background">
      {/* 左侧品牌区 */}
      <div className="relative hidden w-1/2 flex-col justify-between overflow-hidden border-r border-border p-10 lg:flex">
        {/* 网格背景 */}
        <div
          className="pointer-events-none absolute inset-0 opacity-[0.25]"
          style={{
            backgroundImage:
              'linear-gradient(var(--border) 1px, transparent 1px), linear-gradient(90deg, var(--border) 1px, transparent 1px)',
            backgroundSize: '48px 48px',
            maskImage: 'radial-gradient(ellipse 80% 60% at 30% 30%, black, transparent)',
          }}
        />
        {/* 光晕 */}
        <div
          className="pointer-events-none absolute -left-32 top-1/4 h-96 w-96 rounded-full opacity-20 blur-3xl"
          style={{ background: 'radial-gradient(circle, var(--accent), transparent 70%)' }}
        />

        <div className="relative">
          <div className="flex items-center gap-2.5">
            <div className="flex size-7 items-center justify-center rounded-md bg-accent text-sm font-bold text-white">
              M
            </div>
            <span className="text-sm font-semibold tracking-tight text-primary">MindOS</span>
          </div>
        </div>

        <div className="relative max-w-md space-y-4">
          <h2 className="text-2xl font-semibold leading-9 tracking-tight text-primary">
            你的知识、记忆与行动，
            <br />
            在一个地方生长。
          </h2>
          <p className="text-sm leading-6 text-secondary">
            把文档和笔记变成可检索的知识，从对话中提炼可修订的长期记忆。
            Lore 回答问题，写待办前先经过你的审批。
          </p>
          <div className="flex gap-6 pt-2">
            {[
              ['知识库', '可检索、可溯源'],
              ['长期记忆', '可修订、有证据'],
              ['AI 待办', '先审批、后执行'],
            ].map(([label, desc]) => (
              <div key={label} className="space-y-1">
                <div className="text-xs font-medium text-primary">{label}</div>
                <div className="text-[11px] text-tertiary">{desc}</div>
              </div>
            ))}
          </div>
        </div>

        <div className="relative text-[11px] text-tertiary">
          集中部署 · 每个账号独立数据空间
        </div>
      </div>

      {/* 右侧表单区 */}
      <div className="flex w-full flex-col items-center justify-center px-6 py-12 lg:w-1/2">
        <div className="w-full max-w-sm">
          <div className="mb-8 flex items-center gap-2.5 lg:hidden">
            <div className="flex size-7 items-center justify-center rounded-md bg-accent text-sm font-bold text-white">
              M
            </div>
            <span className="text-sm font-semibold tracking-tight text-primary">MindOS</span>
          </div>

          <h1 className="text-xl font-semibold tracking-tight text-primary">{title}</h1>
          {subtitle ? <p className="mt-1.5 text-sm text-secondary">{subtitle}</p> : null}

          <div className="mt-6">{children}</div>
          <div className="mt-6 text-sm text-secondary">{footer}</div>
        </div>
      </div>
    </main>
  )
}
