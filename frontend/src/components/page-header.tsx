import type { ReactNode } from 'react'

type PageHeaderProps = {
  title: string
  actions?: ReactNode
  subtitle?: string
}

export function PageHeader({ title, actions, subtitle }: PageHeaderProps) {
  return (
    <div className="flex h-12 shrink-0 items-center gap-3 border-b border-border px-4">
      <div className="min-w-0">
        <h1 className="truncate text-sm font-semibold text-primary">{title}</h1>
        {subtitle ? <p className="truncate text-[11px] text-tertiary">{subtitle}</p> : null}
      </div>
      {actions ? <div className="ml-auto flex items-center gap-2">{actions}</div> : null}
    </div>
  )
}
