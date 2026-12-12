import { CircleAlert, CircleCheck, Info, X } from 'lucide-react'
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'

import { ToastContext, type ToastTone } from '@/lib/toast'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'

type Props = {
  message: string
  onClose: () => void
  tone: ToastTone
}

const toastStyle = {
  success: {
    label: '操作成功',
    Icon: CircleCheck,
    duration: 4200,
    surface: 'border-border-hover bg-surface text-primary',
    badge: 'bg-success/15 text-success',
  },
  error: {
    label: '操作失败',
    Icon: CircleAlert,
    duration: 7000,
    surface: 'border-danger/40 bg-surface text-primary',
    badge: 'bg-danger/15 text-danger',
  },
  info: {
    label: '提示',
    Icon: Info,
    duration: 4200,
    surface: 'border-border-hover bg-surface text-primary',
    badge: 'bg-accent/15 text-accent',
  },
}

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toast, setToast] = useState<{ id: number; message: string; tone: ToastTone } | null>(null)
  const nextId = useRef(0)
  const notify = useCallback((message: string, tone: ToastTone = 'success') => {
    setToast({ id: ++nextId.current, message, tone })
  }, [])

  return (
    <ToastContext.Provider value={notify}>
      {toast ? (
        <div role="region" aria-label="工作区通知" className="pointer-events-none fixed inset-x-0 top-4 z-[90] flex justify-center px-4">
          <Toast
            key={toast.id}
            message={toast.message}
            tone={toast.tone}
            onClose={() => setToast((current) => current?.id === toast.id ? null : current)}
          />
        </div>
      ) : null}
      {children}
    </ToastContext.Provider>
  )
}

/** 顶部轻提示，自动消失；用于导入/补齐等一次性反馈。 */
function Toast({ message, onClose, tone }: Props) {
  const { label, Icon, duration, surface, badge } = toastStyle[tone]
  const closeRef = useRef(onClose)

  useEffect(() => {
    closeRef.current = onClose
  }, [onClose])

  useEffect(() => {
    const timer = window.setTimeout(() => closeRef.current(), duration)
    return () => window.clearTimeout(timer)
  }, [message, duration])

  return (
    <div
      role={tone === 'error' ? 'alert' : 'status'}
      className={cn(
        'pointer-events-auto flex w-fit max-w-lg items-start gap-3 rounded-lg border px-3 py-2.5 shadow-xl',
        'motion-safe:animate-in motion-safe:fade-in motion-safe:slide-in-from-top-2',
        surface,
      )}
    >
      <span className={cn('grid size-6 shrink-0 place-items-center rounded', badge)}>
        <Icon className="size-3.5" aria-hidden="true" />
      </span>
      <div className="min-w-0 flex-1 space-y-0.5">
        <p className="text-xs font-semibold text-secondary">{label}</p>
        <p className="max-h-[min(40dvh,14rem)] overflow-y-auto text-sm leading-relaxed break-words text-primary">{message}</p>
      </div>
      <Button variant="ghost" size="icon" className="-me-1 -mt-1 size-7 shrink-0" aria-label="关闭提示" onClick={onClose}>
        <X className="size-3.5" aria-hidden="true" />
      </Button>
    </div>
  )
}
