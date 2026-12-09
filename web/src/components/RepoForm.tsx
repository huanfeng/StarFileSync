import { useState, type FormEvent } from 'react'
import type { Endpoint, RepoInput } from '../api'
import { PathField } from './PathField'
import { SelectField } from './SelectField'
import { Button } from './ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from './ui/dialog'
import { Field } from './ui/field'
import { Input } from './ui/input'
import { SelectItem } from './ui/select'

export interface RepoFormProps {
  open: boolean
  onOpenChange(o: boolean): void
  endpoints: Endpoint[]
  onSubmit(r: RepoInput): void
  error?: string | null
  busy?: boolean
}

/** 连接已有备份库的弹窗。新建备份库走「新建任务」向导，这里不提供 */
export function RepoForm({ open, onOpenChange, ...rest }: RepoFormProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>连接已有备份库</DialogTitle>
          <DialogDescription>把存储位置上已经存在的备份库登记到本机，需要输入创建时设置的备份库密码。</DialogDescription>
        </DialogHeader>
        {/* 弹窗关闭时内容卸载，表单状态随之重置 */}
        <Body {...rest} onCancel={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  )
}

function Body({
  endpoints,
  onSubmit,
  onCancel,
  error,
  busy,
}: Omit<RepoFormProps, 'open' | 'onOpenChange'> & { onCancel(): void }) {
  const [name, setName] = useState('')
  const [endpointId, setEndpointId] = useState(endpoints[0]?.id ?? '')
  const [subPath, setSubPath] = useState('')
  const [password, setPassword] = useState('')

  const canSubmit = !busy && name.trim() !== '' && endpointId !== '' && password !== ''

  function submit(ev: FormEvent) {
    ev.preventDefault()
    if (!canSubmit) return
    onSubmit({ name: name.trim(), endpointId, subPath: subPath.trim(), password, mode: 'connect' })
  }

  return (
    <form onSubmit={submit} className="flex flex-col gap-3">
      {error && (
        <div role="alert" className="rounded-sm bg-danger-soft px-3 py-2 text-sm text-danger">
          {error}
        </div>
      )}
      <Field label="名称">
        <Input value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      <SelectField
        label="存储位置"
        value={endpointId}
        onValueChange={setEndpointId}
        disabled={endpoints.length === 0}
        placeholder="选择存储位置"
        hint={endpoints.length === 0 ? '请先创建存储位置' : undefined}
      >
        {endpoints.map((e) => (
          <SelectItem key={e.id} value={e.id}>
            {e.name}
          </SelectItem>
        ))}
      </SelectField>
      <PathField
        label="子路径"
        value={subPath}
        onChange={setSubPath}
        source={endpointId ? { kind: 'endpoint', endpointId } : null}
        hint="备份库在存储位置下的子目录，可留空"
      />
      <Field label="备份库密码">
        <Input type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
      </Field>
      <DialogFooter>
        <Button onClick={onCancel}>取消</Button>
        <Button type="submit" variant="primary" disabled={!canSubmit}>
          连接备份库
        </Button>
      </DialogFooter>
    </form>
  )
}
