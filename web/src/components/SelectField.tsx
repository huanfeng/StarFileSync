import { useId, type ComponentProps, type ReactNode } from 'react'
import { Label } from './ui/label'
import { Select, SelectContent, SelectTrigger, SelectValue } from './ui/select'

/** 标签 + 下拉框。Radix Select 的根节点不接收 id，所以要把 id 放到 Trigger 上，标签才能关联到控件 */
export function SelectField({
  label,
  hint,
  placeholder,
  children,
  ...selectProps
}: {
  label: string
  hint?: ReactNode
  placeholder?: string
  children: ReactNode
} & Omit<ComponentProps<typeof Select>, 'children'>) {
  const id = useId()
  return (
    <div className="flex flex-col gap-1">
      <Label htmlFor={id}>{label}</Label>
      <Select {...selectProps}>
        <SelectTrigger id={id}>
          <SelectValue placeholder={placeholder} />
        </SelectTrigger>
        <SelectContent>{children}</SelectContent>
      </Select>
      {hint && <p className="text-xs text-muted">{hint}</p>}
    </div>
  )
}
