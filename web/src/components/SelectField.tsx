import { cn, Field, Label, Select, type Option } from '@star/ui'
import { useId, type ReactNode } from 'react'

/** 标签 + 下拉框。starui 的 Select 不接收 aria-label，不想显示标签时用 hideLabel 只留给读屏软件 */
export function SelectField({
  label,
  hint,
  hideLabel,
  className,
  ...select
}: {
  label: string
  hint?: ReactNode
  hideLabel?: boolean
  /** 作用在下拉框上（如宽度） */
  className?: string
  value: string
  onValueChange(v: string): void
  options: Option[]
  placeholder?: string
  disabled?: boolean
}) {
  const id = useId()
  const control = <Select id={id} className={cn('data-[placeholder]:text-muted', className)} {...select} />
  if (!hideLabel) {
    return (
      <Field label={label} hint={hint}>
        {control}
      </Field>
    )
  }
  return (
    <div>
      <Label htmlFor={id} className="sr-only">
        {label}
      </Label>
      {control}
    </div>
  )
}
