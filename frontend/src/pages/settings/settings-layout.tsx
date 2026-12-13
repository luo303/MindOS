import type { ReactNode } from 'react'

import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

/**
 * 设置子页内容区：每个子页独立渲染，自己承担滚动。
 *
 * 分类导航在外壳里（宽屏见 AppShell 的 SettingsNav，窄屏见 SettingsShell
 * 顶部标签），这里只负责限宽居中；设置项是"标签在左、值在右"的表格，
 * 铺满宽屏会把两端拉得很远，反而难读。
 */
export function SettingsLayout({ children }: { children: ReactNode }) {
  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <div className="mx-auto w-full max-w-4xl px-6 py-8">{children}</div>
    </div>
  )
}

/** 设置面板的加载占位：按行数画骨架，各子页复用。 */
export function SettingsLoadingPanel({ rows }: { rows: number }) {
  return (
    <SettingsPanel aria-busy aria-label="正在加载">
      <p className="sr-only">正在加载</p>
      <div className="space-y-3 p-4">
        {Array.from({ length: rows }, (_, index) => (
          <div key={index} className="flex items-center justify-between gap-4">
            <Skeleton className="h-3.5 w-32" />
            <Skeleton className="h-3.5 w-20" />
          </div>
        ))}
      </div>
    </SettingsPanel>
  )
}

/** 一组设置：标题 + 一句说明 + 内容。 */
export function SettingsSection({
  id,
  title,
  description,
  actions,
  children,
}: {
  id: string
  title: string
  description?: string
  actions?: ReactNode
  children: ReactNode
}) {
  return (
    <section id={id} aria-labelledby={`${id}-heading`} className="scroll-mt-6 pb-10">
      <div className="mb-3 flex items-end justify-between gap-4">
        <div className="min-w-0">
          <h2 id={`${id}-heading`} className="text-[15px] font-semibold tracking-tight text-primary">
            {title}
          </h2>
          {description ? <p className="mt-0.5 text-xs leading-5 text-tertiary">{description}</p> : null}
        </div>
        {actions ? <div className="flex shrink-0 items-center gap-2">{actions}</div> : null}
      </div>
      {children}
    </section>
  )
}

/** 内容面：细边框卡片，行与行之间用分隔线。 */
export function SettingsPanel({
  children,
  className,
  ...aria
}: {
  children: ReactNode
  className?: string
  'aria-label'?: string
  'aria-busy'?: boolean
}) {
  // 带名称的 region：读屏器可在区块间跳转，测试也能按名称定位这一块。
  return (
    <div
      role="region"
      className={cn('overflow-hidden rounded-xl border border-border bg-surface', className)}
      {...aria}
    >
      {children}
    </div>
  )
}

export function SettingsRow({
  icon,
  title,
  subtitle,
  trailing,
  children,
}: {
  icon?: ReactNode
  title: ReactNode
  subtitle?: ReactNode
  trailing?: ReactNode
  children?: ReactNode
}) {
  return (
    <div className="px-4 py-3">
      <div className="flex items-center gap-3">
        {icon ? <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-surface-hover text-secondary">{icon}</span> : null}
        <div className="min-w-0 flex-1">
          <div className="truncate text-[13px] font-medium text-primary">{title}</div>
          {subtitle ? <div className="mt-0.5 truncate text-xs text-tertiary">{subtitle}</div> : null}
        </div>
        {trailing ? <div className="flex shrink-0 items-center gap-2">{trailing}</div> : null}
      </div>
      {children ? <div className="mt-3">{children}</div> : null}
    </div>
  )
}

/** 键值信息行：标签在左，值在右，值过长时换行而不是撑破布局。 */
export function SettingsField({ label, value, mono }: { label: string; value: ReactNode; mono?: boolean }) {
  return (
    <div className="flex items-baseline justify-between gap-4 py-1.5">
      <dt className="shrink-0 text-xs text-tertiary">{label}</dt>
      <dd className={cn('min-w-0 text-right text-xs text-primary break-words', mono && 'font-mono text-[11px]')}>{value}</dd>
    </div>
  )
}

/** 键值分组：分组标题 + 若干 SettingsField。 */
export function SettingsFieldGroup({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="px-4 py-3">
      <h3 className="mb-1.5 text-[11px] font-medium uppercase tracking-wide text-tertiary">{title}</h3>
      <dl>{children}</dl>
    </div>
  )
}

/**
 * 开关。原生 checkbox 换成滑块外观，但仍保留键盘与禁用行为；
 * role="switch" 让读屏器播报"开关"，测试按 name 就能找到它。
 */
export function Switch({
  checked,
  onChange,
  disabled,
  ariaLabel,
}: {
  checked: boolean
  onChange: (checked: boolean) => void
  disabled?: boolean
  ariaLabel: string
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={ariaLabel}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={cn(
        'relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors disabled:cursor-not-allowed disabled:opacity-50',
        checked ? 'border-accent bg-accent' : 'border-border-hover bg-surface-active',
      )}
    >
      <span
        className={cn(
          'absolute size-3.5 rounded-full bg-white shadow-sm transition-transform',
          checked ? 'translate-x-[18px]' : 'translate-x-[2px]',
        )}
      />
    </button>
  )
}
