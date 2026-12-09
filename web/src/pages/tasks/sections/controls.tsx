import { useQueryClient } from '@tanstack/react-query'
import { forwardRef, useId, useState, type ReactNode, type SelectHTMLAttributes } from 'react'
import type { Endpoint } from '../../../api'
import { EndpointDialog } from '../../../components/EndpointDialog'
import { Label } from '../../../components/ui/label'
import { cn } from '../../../lib/cn'
import { qk, useEndpoints } from '../../../lib/queries'

/** 原生下拉框，样式与 Input 一致（原生控件对键盘与测试都更可靠） */
export const NativeSelect = forwardRef<HTMLSelectElement, SelectHTMLAttributes<HTMLSelectElement>>(function NativeSelect(
  { className, ...props },
  ref,
) {
  return (
    <select
      ref={ref}
      className={cn(
        'h-8 w-full rounded-sm border border-border bg-surface px-2 text-sm text-text outline-none transition-colors focus:border-accent focus:ring-2 focus:ring-[var(--ring)] disabled:opacity-50',
        className,
      )}
      {...props}
    />
  )
})

/** 分段式单选（role=radio），与存储位置弹窗的类型选择一致 */
export function Segmented<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: T | null
  options: { value: T; label: string }[]
  onChange(v: T): void
}) {
  return (
    <div role="radiogroup" aria-label={label} className="inline-flex w-fit rounded-sm border border-border p-0.5">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={value === o.value}
          onClick={() => onChange(o.value)}
          className={cn(
            'rounded-sm px-3 py-1 text-sm transition-colors',
            value === o.value ? 'bg-accent text-accent-fg' : 'text-muted hover:bg-surface-hover hover:text-text',
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  )
}

const NEW = '__new__'

/**
 * 存储位置下拉，末尾带「+ 新的存储位置…」。选它会打开存储位置弹窗，
 * 保存后刷新列表并自动选中新位置，当前页面的其它内容不受影响。
 */
export function EndpointSelect({
  label,
  value,
  onChange,
  hint,
}: {
  label: string
  value: string
  onChange(id: string): void
  hint?: ReactNode
}) {
  const id = useId()
  const qc = useQueryClient()
  const endpoints = useEndpoints()
  const [dialog, setDialog] = useState(false)
  const list = endpoints.data ?? []

  function saved(e: Endpoint) {
    // 先放进缓存，下拉立刻有这个选项；再后台刷新
    qc.setQueryData<Endpoint[]>(qk.endpoints, (old) => [...(old ?? []).filter((x) => x.id !== e.id), e])
    void qc.invalidateQueries({ queryKey: qk.endpoints })
    setDialog(false)
    onChange(e.id)
  }

  return (
    <div className="flex flex-col gap-1">
      <Label htmlFor={id}>{label}</Label>
      <NativeSelect
        id={id}
        value={value}
        onChange={(ev) => (ev.target.value === NEW ? setDialog(true) : onChange(ev.target.value))}
      >
        <option value="" disabled>
          {endpoints.isPending ? '加载中…' : '请选择存储位置'}
        </option>
        {list.map((e) => (
          <option key={e.id} value={e.id}>
            {e.name}
          </option>
        ))}
        <option value={NEW}>+ 新的存储位置…</option>
      </NativeSelect>
      {endpoints.error ? (
        <p role="alert" className="text-xs text-danger">
          加载存储位置失败：{endpoints.error.message}
        </p>
      ) : hint ? (
        <p className="text-xs text-muted">{hint}</p>
      ) : null}
      <EndpointDialog open={dialog} onOpenChange={setDialog} onSaved={saved} />
    </div>
  )
}

/** 分组标题 + 内容；编辑页纵向排列这些分组 */
export function SectionCard({ title, description, children }: { title: string; description?: ReactNode; children: ReactNode }) {
  return (
    <section aria-label={title} className="flex flex-col gap-3 rounded-md border border-border bg-surface p-4 shadow-sm">
      <div>
        <h2 className="text-sm font-semibold">{title}</h2>
        {description && <p className="mt-0.5 text-xs text-muted">{description}</p>}
      </div>
      {children}
    </section>
  )
}
