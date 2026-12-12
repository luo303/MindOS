import { cn } from '@/lib/utils'

export type Tone = 'ok' | 'warn' | 'danger' | 'muted' | 'accent' | 'neutral' | 'success' | 'warning'

const toneClass: Record<Tone, string> = {
  ok: 'border-success/30 bg-success/10 text-success',
  success: 'border-success/30 bg-success/10 text-success',
  warn: 'border-warning/30 bg-warning/10 text-warning',
  warning: 'border-warning/30 bg-warning/10 text-warning',
  danger: 'border-danger/30 bg-danger/10 text-danger',
  muted: 'border-border bg-surface-hover text-secondary',
  neutral: 'border-border bg-surface-hover text-secondary',
  accent: 'border-accent/30 bg-accent/10 text-accent',
}

/**
 * 状态标签。颜色只表达"要不要处理"，具体含义由文字说清：
 * 只靠颜色区分状态对色觉障碍用户不可用，所以文案永远和颜色一起出现。
 */
export function StatusPill({ tone, children }: { tone: Tone; children: string }) {
  return (
    <span
      className={cn(
        'inline-flex items-center gap-1 whitespace-nowrap rounded border px-1.5 py-0.5 text-[11px] font-medium leading-4',
        toneClass[tone],
      )}
    >
      {children}
    </span>
  )
}
