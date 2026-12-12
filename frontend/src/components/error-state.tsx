import { RotateCw } from 'lucide-react'

import { Button } from '@/components/ui/button'

type ErrorStateProps = {
  title: string
  description: string
  onRetry?: () => void
  retrying?: boolean
}

export function ErrorState({ title, description, onRetry, retrying = false }: ErrorStateProps) {
  return (
    <div role="alert" className="flex flex-col items-center justify-center gap-3 px-6 py-16 text-center">
      <div className="text-sm font-medium text-danger">{title}</div>
      <div className="max-w-sm text-xs leading-relaxed text-secondary">{description}</div>
      {onRetry ? (
        <Button variant="outline" size="sm" onClick={onRetry} disabled={retrying}>
          <RotateCw className={retrying ? 'spinner' : ''} aria-hidden="true" />
          重试
        </Button>
      ) : null}
    </div>
  )
}
