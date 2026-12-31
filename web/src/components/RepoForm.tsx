import { useId, useState, type FormEvent } from 'react'
import { Button, Dialog, Field, Input } from '@star/ui'
import type { Endpoint, RepoInput } from '../api'
import { useDialogSession, useDiscardGuard } from '../lib/dialogForm'
import { FormField } from './FormField'
import { PathField } from './PathField'
import { SelectField } from './SelectField'
import { Segmented } from './Segmented'

export interface RepoFormProps {
  open: boolean
  onOpenChange(o: boolean): void
  endpoints: Endpoint[]
  onSubmit(r: RepoInput): void
  error?: string | null
  busy?: boolean
}

/** 新建 / 连接备份库的弹窗（新建需确认密码） */
export function RepoForm(props: RepoFormProps) {
  // 每次打开都从空表单开始
  const session = useDialogSession(props.open)
  return <Form key={session} {...props} />
}

function Form({ open, onOpenChange, endpoints, onSubmit, error, busy }: RepoFormProps) {
  const formId = useId()
  const [name, setName] = useState('')
  const [endpointId, setEndpointId] = useState(endpoints[0]?.id ?? '')
  const [subPath, setSubPath] = useState('')
  const [password, setPassword] = useState('')
  const [confirm, setConfirm] = useState('')
  const [mode, setMode] = useState<'create' | 'connect'>('create')

  const creating = mode === 'create'
  const mismatch = creating && confirm !== '' && confirm !== password
  const canSubmit =
    !busy && name.trim() !== '' && endpointId !== '' && password !== '' && (!creating || confirm === password)

  const [initialEndpointId] = useState(endpointId)
  const dirty = name !== '' || subPath !== '' || password !== '' || confirm !== '' || endpointId !== initialEndpointId
  const { cancel, confirmNode } = useDiscardGuard(dirty, () => onOpenChange(false))

  function submit(ev: FormEvent) {
    ev.preventDefault()
    if (!canSubmit) return
    onSubmit({ name: name.trim(), endpointId, subPath: subPath.trim(), password, mode })
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title="新建或连接备份库"
      description="在存储位置上新建备份库，或将已有备份库登记到本机（需提供创建时设置的备份库密码）。"
      dirty={dirty}
      busy={busy}
      footer={
        <>
          <Button type="button" disabled={busy} onClick={() => void cancel()}>
            取消
          </Button>
          <Button type="submit" form={formId} variant="primary" loading={busy} disabled={!canSubmit}>
            {creating ? '新建备份库' : '连接备份库'}
          </Button>
        </>
      }
    >
      <form id={formId} onSubmit={submit} className="flex flex-col gap-4">
        {error && (
          <div role="alert" className="rounded-xl bg-danger-soft px-3 py-2 text-sm text-danger">
            {error}
          </div>
        )}
        <Segmented
          label="备份库处理方式"
          value={mode}
          options={[
            { value: 'create', label: '新建' },
            { value: 'connect', label: '连接已有' },
          ]}
          onChange={(v) => setMode(v as 'create' | 'connect')}
        />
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
          options={endpoints.map((e) => ({ value: e.id, label: e.name }))}
        />
        <PathField
          label="子路径"
          value={subPath}
          onChange={setSubPath}
          source={endpointId ? { kind: 'endpoint', endpointId } : null}
          hint="备份库在存储位置下的子目录，可留空"
        />
        <Field label="备份库密码" hint={creating ? '用于加密备份，密码丢失无法恢复，请妥善保存' : undefined}>
          <Input type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </Field>
        {creating && (
          <FormField label="确认密码" error={mismatch ? '两次输入的密码不一致' : undefined}>
            <Input type="password" autoComplete="new-password" value={confirm} onChange={(e) => setConfirm(e.target.value)} />
          </FormField>
        )}
        {confirmNode}
      </form>
    </Dialog>
  )
}
