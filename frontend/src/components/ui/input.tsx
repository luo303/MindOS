import type { InputHTMLAttributes, MouseEvent } from 'react'

import { cn } from '@/lib/utils'

const pickerTypes = new Set(['date', 'datetime-local', 'month', 'time', 'week'])

/** 文本框；日期类型点击整框打开浏览器原生选择器。 */
export function Input({ className, type = 'text', onClick, ...props }: InputHTMLAttributes<HTMLInputElement>) {
  const isPicker = pickerTypes.has(type)

  function handlePickerClick(event: MouseEvent<HTMLInputElement>) {
    onClick?.(event)
    const input = event.currentTarget
    if (event.defaultPrevented || input.disabled || input.readOnly) {
      return
    }
    try {
      input.showPicker?.()
    } catch {
      return
    }
  }

  return (
    <input
      data-slot="input"
      type={type}
      onClick={isPicker ? handlePickerClick : onClick}
      className={cn(
        'flex h-8 w-full min-w-0 rounded-md border border-border bg-transparent px-2.5 py-1 text-sm text-primary transition-colors outline-none',
        'placeholder:text-tertiary hover:border-border-hover focus-visible:border-accent focus-visible:ring-1 focus-visible:ring-accent/40',
        'disabled:cursor-not-allowed disabled:opacity-50',
        isPicker && 'cursor-pointer read-only:cursor-default',
        className,
      )}
      {...props}
    />
  )
}
