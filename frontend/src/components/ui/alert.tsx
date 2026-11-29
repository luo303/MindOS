import { TriangleAlert } from 'lucide-react'
import type { ReactNode } from 'react'

import { cn } from '@/lib/utils'

type Props = { title?: string; children: ReactNode; className?: string }

export function Alert({ title, children, className }: Props) {
  return (
    <div role="alert" className={cn('border-destructive/40 bg-destructive/5 flex items-start gap-2 rounded-md border px-3 py-2 text-sm', className)}>
      <TriangleAlert className="text-destructive mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <div className="min-w-0 break-words">
        {title ? <p className="font-medium">{title}</p> : null}
        {children}
      </div>
    </div>
  )
}
