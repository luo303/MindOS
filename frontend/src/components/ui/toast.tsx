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
    label: '操作成功', Icon: CircleCheck, duration: 4200,
    surface: 'border-emerald-300 border-s-emerald-600 bg-emerald-50 text-emerald-950 dark:border-emerald-800 dark:border-s-emerald-400 dark:bg-emerald-950 dark:text-emerald-50',
    badge: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900 dark:text-emerald-200',
  },
  error: {
    label: '操作失败', Icon: CircleAlert, duration: 7000,
    surface: 'border-rose-300 border-s-rose-600 bg-rose-50 text-rose-950 dark:border-rose-800 dark:border-s-rose-400 dark:bg-rose-950 dark:text-rose-50',
    badge: 'bg-rose-100 text-rose-800 dark:bg-rose-900 dark:text-rose-200',
  },
  info: {
    label: '提示', Icon: Info, duration: 4200,
    surface: 'border-sky-300 border-s-sky-600 bg-sky-50 text-sky-950 dark:border-sky-800 dark:border-s-sky-400 dark:bg-sky-950 dark:text-sky-50',
    badge: 'bg-sky-100 text-sky-800 dark:bg-sky-900 dark:text-sky-200',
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
        <div role="region" aria-label="工作区通知" className="pointer-events-none relative z-[90] h-0 shrink-0">
          <div className="absolute inset-x-0 top-3 flex justify-center px-3 sm:top-4 sm:px-6">
            <Toast
              key={toast.id}
              message={toast.message}
              tone={toast.tone}
              onClose={() => setToast((current) => current?.id === toast.id ? null : current)}
            />
          </div>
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
        'pointer-events-auto flex w-fit min-w-0 max-w-lg items-start gap-3 rounded-xl border border-s-4 p-3 shadow-lg motion-safe:animate-in motion-safe:fade-in motion-safe:slide-in-from-top-1',
        surface,
      )}
    >
      <span className={cn('grid size-8 shrink-0 place-items-center rounded-lg', badge)}>
        <Icon className="size-[18px]" aria-hidden="true" />
      </span>
      <div className="min-w-0 flex-1 space-y-0.5">
        <p className="text-sm font-semibold">{label}</p>
        <p className="max-h-[min(40dvh,14rem)] overflow-y-auto text-sm leading-relaxed break-words">{message}</p>
      </div>
      <Button variant="ghost" size="icon" className="-mt-0.5 -me-0.5 size-8 shrink-0" aria-label="关闭提示" onClick={onClose}>
        <X className="size-4" aria-hidden="true" />
      </Button>
    </div>
  )
}
