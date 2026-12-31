import { cn } from '@star/ui'

/** 分段式单选（role=radio）；starui 暂无对应组件 */
export function Segmented<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: T | null
  options: { value: T; label: string; disabled?: boolean }[]
  onChange(v: T): void
}) {
  return (
    <div role="radiogroup" aria-label={label} className="inline-flex w-fit rounded-xl border border-border bg-surface-2 p-1">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={value === o.value}
          disabled={o.disabled}
          onClick={() => onChange(o.value)}
          className={cn(
            'rounded-lg px-3 py-1 text-sm transition-colors disabled:opacity-40',
            value === o.value ? 'bg-surface font-medium text-accent shadow-sm' : 'text-muted hover:text-text',
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  )
}
