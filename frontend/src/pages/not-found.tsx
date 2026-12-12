import { Link } from 'react-router'
import { Compass } from 'lucide-react'

export function NotFoundPage() {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-4 text-center">
      <Compass className="size-10 text-tertiary opacity-50" aria-hidden="true" />
      <div className="space-y-1">
        <h1 className="text-lg font-semibold text-primary">页面不存在</h1>
        <p className="text-sm text-secondary">你访问的地址可能已被移动或删除。</p>
      </div>
      <Link
        to="/"
        className="inline-flex h-8 items-center rounded-md border border-border px-3 text-sm font-medium text-primary transition-colors hover:bg-surface-hover"
      >
        返回工作台
      </Link>
    </div>
  )
}
