import { forwardRef, type TextareaHTMLAttributes } from 'react'

import { cn } from '@/lib/utils'

export const Textarea = forwardRef<HTMLTextAreaElement, TextareaHTMLAttributes<HTMLTextAreaElement>>(
  function Textarea({ className, ...props }, ref) {
    return (
      <textarea
        ref={ref}
        data-slot="textarea"
        className={cn(
          'flex min-h-20 w-full rounded-md border border-border bg-transparent px-2.5 py-2 text-sm text-primary transition-colors outline-none',
          'placeholder:text-tertiary hover:border-border-hover focus-visible:border-accent focus-visible:ring-1 focus-visible:ring-accent/40',
          'disabled:cursor-not-allowed disabled:opacity-50 resize-none',
          className,
        )}
        {...props}
      />
    )
  },
)
