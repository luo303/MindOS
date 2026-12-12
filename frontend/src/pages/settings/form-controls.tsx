import { useId, type InputHTMLAttributes, type ReactNode } from 'react'

import { cn } from '@/lib/utils'

/** 表单里的一行：标签在上、控件在下。标签与控件靠 id 关联，点标签能聚焦。 */
export function FormField({
  label,
  hint,
  optional = false,
  className,
  children,
}: {
  label: string
  hint?: string
  optional?: boolean
  className?: string
  /** 把生成的控件 id 回传给调用方，调用方把它贴到自己的 Input 上。 */
  children: (controlId: string) => ReactNode
}) {
  const id = useId()
  return (
    <div className={cn('space-y-1.5', className)}>
      {/* 「可选」紧跟标签而不是推到行尾：多列窄栏里靠右的提示会读起来像属于下一列。 */}
      <div className="flex items-baseline gap-2">
        <label htmlFor={id} className="text-xs font-medium text-primary">
          {label}
        </label>
        {optional ? <span className="text-[11px] text-tertiary">可选</span> : null}
      </div>
      {children(id)}
      {hint ? <p className="text-[11px] leading-4 text-tertiary">{hint}</p> : null}
    </div>
  )
}

/**
 * 复选框。原生 appearance 去掉后由这里统一勾选外观，
 * 但元素仍是 <input type="checkbox">：语义、键盘与表单提交都不变。
 */
export function Checkbox({ className, ...props }: InputHTMLAttributes<HTMLInputElement>) {
  return (
    <input
      type="checkbox"
      className={cn(
        'size-3.5 shrink-0 appearance-none rounded-[4px] border border-border-hover bg-transparent transition-colors',
        'checked:border-accent checked:bg-accent checked:bg-center checked:bg-no-repeat',
        // 勾号用背景图绘制，不引入图标依赖，也不改变 input 的语义。
        "checked:bg-[url(\"data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 16 16' fill='none'%3E%3Cpath d='M3.5 8.5l3 3 6-6.5' stroke='white' stroke-width='2' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E\")]",
        'focus-visible:border-accent focus-visible:ring-1 focus-visible:ring-accent/40',
        'disabled:cursor-not-allowed disabled:opacity-50',
        className,
      )}
      {...props}
    />
  )
}

/** 带复选框的一行选项，例如"清除已保存的 Key"。整行都可点。 */
export function CheckboxRow({ label, ...props }: { label: string } & InputHTMLAttributes<HTMLInputElement>) {
  return (
    <label className="flex w-fit cursor-pointer items-center gap-2 text-xs text-secondary">
      <Checkbox {...props} />
      {label}
    </label>
  )
}
