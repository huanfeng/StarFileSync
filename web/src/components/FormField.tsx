import { Field } from '@star/ui'
import type { ReactElement, ReactNode } from 'react'

/** starui 的 Field + 会被读屏软件即时播报的错误（Field 自带的 error 没有 role="alert"） */
export function FormField({
  label,
  hint,
  error,
  children,
}: {
  label: string
  hint?: ReactNode
  error?: string | null
  children: ReactElement<{ id?: string }>
}) {
  return (
    <Field label={label} hint={error ? <span role="alert" className="text-danger">{error}</span> : hint}>
      {children}
    </Field>
  )
}
