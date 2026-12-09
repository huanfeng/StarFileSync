import { FolderOpen } from 'lucide-react'
import { useId, useState, type ReactNode } from 'react'
import { PathPicker, type PickerSource } from './PathPicker'
import { Button } from './ui/button'
import { Input } from './ui/input'
import { Label } from './ui/label'

export interface PathFieldProps {
  value: string
  onChange(v: string): void
  /** 为 null 时「浏览…」不可用（例如连接信息还没填） */
  source: PickerSource | null
  placeholder?: string
  label: string
  hint?: ReactNode
  error?: string
}

/** 路径输入框 + 「浏览…」。浏览只是辅助，输入框始终可以手动填写 */
export function PathField({ value, onChange, source, placeholder, label, hint, error }: PathFieldProps) {
  const id = useId()
  const [open, setOpen] = useState(false)
  return (
    <div className="flex flex-col gap-1">
      <Label htmlFor={id}>{label}</Label>
      <div className="flex gap-2">
        <Input
          id={id}
          className="font-mono"
          value={value}
          placeholder={placeholder}
          aria-invalid={error ? true : undefined}
          onChange={(e) => onChange(e.target.value)}
        />
        <Button disabled={!source} onClick={() => setOpen(true)}>
          <FolderOpen className="size-4" />
          浏览…
        </Button>
      </div>
      {error ? (
        <p role="alert" className="text-xs text-danger">
          {error}
        </p>
      ) : hint ? (
        <p className="text-xs text-muted">{hint}</p>
      ) : null}
      {source && (
        <PathPicker
          open={open}
          onOpenChange={setOpen}
          source={source}
          initialPath={value.trim()}
          onPick={onChange}
          title={`选择${label}`}
        />
      )}
    </div>
  )
}
