import { RefreshCw, TriangleAlert } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'

type ErrorStateProps = {
  title: string
  description: string
  onRetry?: () => void
  retrying?: boolean
}

export function ErrorState({ title, description, onRetry, retrying = false }: ErrorStateProps) {
  return (
    <Card role="alert" className="border-destructive/40">
      <div data-slot="card-header" className="flex flex-col gap-1 px-5">
        <h3 data-slot="card-title" className="font-semibold flex items-center gap-2 text-base">
          <TriangleAlert className="text-destructive size-4" aria-hidden="true" />
          {title}
        </h3>
        <p data-slot="card-description" className="text-muted-foreground text-sm break-words">{description}</p>
      </div>
      {onRetry ? (
        <div data-slot="card-footer" className="flex items-center px-5">
          <Button variant="outline" size="sm" onClick={onRetry} disabled={retrying}>
            <RefreshCw aria-hidden="true" />
            重试
          </Button>
        </div>
      ) : null}
    </Card>
  )
}
